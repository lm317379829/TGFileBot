package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xAmarnath/gogram/telegram"
)

// Task 代表一个下载分片任务
type Task struct {
	ContentStart int64             // 任务请求的数据起点（绝对位置）
	ContentEnd   int64             // 任务请求的数据终点（绝对位置）
	Error        error             // 下载过程中产生的错误
	Done         bool              // 是否已成功
	Content      chan []byte       // 下载到的二进制内容
	Budget       *streamTaskBudget // worker and HTTP consumer share one total budget
}

// Stream 结构体用于管理大文件的并发下载和流式传输
type Stream struct {
	TaskMu              sync.Mutex    // preserves assignment/enqueue order without holding the media lock
	RefreshGate         chan struct{} // serializes reference queries while each waiter can cancel
	RequestID           string        // associates worker retries with its HTTP transfer
	ContentIdentity     string        // stable identity of the bytes initially requested
	MessageCache        *MsCache
	MessageCacheVersion int64
	Ctx                 context.Context        // 请求派生上下文, 用于取消下载
	Cancel              context.CancelFunc     // 当前流的取消函数，不取消父请求
	Workers             int                    // 下载并发协程数
	MID                 int32                  // Telegram 消息 ID
	CID                 int64                  // Telegram 频道/会话 ID
	ChunkSize           int64                  // 每个下载分片的大小（通常 512KB 或 1MB）
	ContentSize         int64                  // 文件的总大小
	MaxCacheSize        int64                  // 最大缓存大小
	HeadSize            int64                  // 头部缓存大小
	TailSize            int64                  // 尾部缓存大小
	TaskStart           *int64                 // 当前已分配任务的下载起点
	TaskEnd             *int64                 // 当前已分配任务的下载终点
	FileName            string                 // 文件名
	Error               error                  // 整个流运行过程中的错误
	Version             atomic.Int64           // 文件版本号, 因引用过期刷新后递增
	Init                atomic.Bool            // 是否已经初始化
	Cate                string                 // 客户端类别 ("user"/"bot"), 用于标记主客户端 TCP 状态
	Mutex               *sync.Mutex            // 用于保护并发安全
	Tasks               chan *Task             // 任务管道, 用于向工作协程分发下载任务
	Client              *telegram.Client       // Gogram 客户端实例
	Src                 *telegram.MessageMedia // Telegram 消息媒体源
	Ms                  []telegram.NewMessage  // Telegram 消息
	Pools               []*telegram.WorkerPool // 每个工作协程的独立连接池 (Pools[numTask-1])
}

// newTask 初始化并返回一个 Task 对象
func newTask() *Task {
	return &Task{
		Error:   nil,
		Content: make(chan []byte, 1),
	}
}

// newStream 初始化并返回一个 Stream 对象, 负责管理特定文件的流式下载
func newStream(ctx context.Context, client *telegram.Client, media telegram.MessageMedia, workers int, mid int32, cid, contentSize int64, name, cate string) *Stream {
	// 根据并发数动态调整分片大小
	chunkSize := int64(1 * 1024 * 1024)
	// 默认 32MB 缓存
	maxCacheSize := infos.Conf.Load().MaxSize
	if maxCacheSize <= 0 {
		maxCacheSize = 32 * 1024 * 1024
	}
	// Bound allocations by actual work, before converting to platform-sized int.
	chunks := int64(1)
	if contentSize > 0 {
		chunks = 1 + (contentSize-1)/chunkSize
	}
	workers = boundedWorkers(workers)
	if int64(workers) > chunks {
		workers = int(chunks)
	}
	queueChunks := max(int64(1), maxCacheSize/chunkSize)
	queueChunks = min(queueChunks, chunks, int64(64))
	maxChans := int(queueChunks)
	// 注意：HeadSize/TailSize 不在此处计算，而是由调用方在拿到文件大小后
	// 调用 mediaCacheSizes(size, maxCacheSize) 统一算出并赋值，避免两处重复计算互相覆盖
	identity, _ := contentIdentity(media)
	ctx, cancel := context.WithCancel(ctx)
	return &Stream{
		RefreshGate:     make(chan struct{}, 1),
		ContentIdentity: identity,
		Ctx:             ctx,
		Cancel:          cancel,
		Client:          client,
		Src:             &media,
		Workers:         workers,
		FileName:        name,
		MID:             mid,
		CID:             cid,
		Cate:            cate,
		ContentSize:     contentSize,
		ChunkSize:       chunkSize, // 这里设置了固定值, 可以根据需要调整
		MaxCacheSize:    maxCacheSize,
		Tasks:           make(chan *Task, maxChans),
		Mutex:           new(sync.Mutex),
		TaskStart:       new(int64),
		TaskEnd:         new(int64),
		Pools:           make([]*telegram.WorkerPool, workers), // 每个工作协程一个独立 slot
	}
}

// start 启动工作协程开始下载任务
func (stream *Stream) start(contentStart, contentEnd int64) {
	if contentEnd < contentStart {
		return
	}
	// Count every aligned chunk touched by the inclusive range before converting to int.
	count := int64(1) + contentEnd/stream.ChunkSize - contentStart/stream.ChunkSize
	if count > int64(stream.Workers) {
		count = int64(stream.Workers)
	}
	maxTasks := int(count)

	for numTask := 1; numTask <= maxTasks; numTask++ {
		safeGo(func() {
			stream.download(numTask, contentStart, contentEnd)
		})
	}
}

// download 是工作协程的核心逻辑, 负责循环领取并下载文件分片
func (stream *Stream) download(numTask int, contentStart, contentEnd int64) {
	// panic 兜底由调用方 safeGo 统一负责, 此处 defer 仅负责关闭该协程专属连接池。
	// 注意: panic 时本 defer 仍会执行(先于外层 safeGo 的 recover), 保证连接池不泄漏。
	defer func() {
		if len(stream.Pools) > numTask-1 {
			if pool := stream.Pools[numTask-1]; pool != nil {
				pool.Close()
				stream.Pools[numTask-1] = nil
			}
		}
	}()
	for {
		if stream.Ctx.Err() != nil {
			return
		}
		maxWait := 3
		chunkSize := stream.ChunkSize
		if stream.Init.CompareAndSwap(false, true) {
			maxWait = 4
		}

		stream.TaskMu.Lock()
		if stream.Ctx.Err() != nil {
			stream.TaskMu.Unlock()
			return
		}
		task := newTask()
		state := infos
		task.Budget = newStreamTaskBudget(stream.Ctx, streamTaskTimeout, func() int64 { return state.WaitUntil.Load() })
		budgetCtx := task.Budget.Context()
		// 计算当前任务的下载范围
		if *stream.TaskStart == 0 {
			task.ContentStart = contentStart
		} else {
			task.ContentStart = *stream.TaskStart
		}
		// 处理偏移量, 确保分片按照 ChunkSize 对齐, 提高 Telegram 服务器读取效率
		offset := task.ContentStart - (task.ContentStart/chunkSize)*chunkSize
		task.ContentStart = task.ContentStart - offset
		task.ContentEnd = task.ContentStart + chunkSize - 1

		// 如果下载起点超过了请求范围, 则结束下载
		if task.ContentStart > contentEnd {
			task.Budget.Close()
			stream.TaskMu.Unlock()
			return
		}

		// 将任务推入管道供下游消费（HTTP 响应层）
		// 同时监听 task budget, 防止 clean() 或预算耗尽后 Tasks 缓冲区写满导致协程永久阻塞
		select {
		case <-budgetCtx.Done():
			task.Budget.Close()
			stream.TaskMu.Unlock()
			return
		case stream.Tasks <- task:
			// 成功发送任务
		}

		// 更新流的状态, 为下一个任务做准备
		*stream.TaskStart = task.ContentEnd + 1
		*stream.TaskEnd = *stream.TaskStart + chunkSize - 1
		stream.TaskMu.Unlock()

		if !stream.downloadTask(numTask, task, offset, contentEnd, maxWait) {
			return
		}
	}
}

func (stream *Stream) downloadTask(numTask int, task *Task, offset, contentEnd int64, maxWait int) bool {
	return stream.downloadTaskWithChunk(numTask, task, offset, contentEnd, maxWait,
		func(ctx context.Context, media telegram.MessageMedia, start, end int64, chunkSize int, opts *telegram.DownloadOptions) ([]byte, string, error) {
			opts.WorkerPool = stream.handlePool(numTask, media, ctx)
			return stream.Client.DownloadChunkRangeContext(ctx, media, start, end, chunkSize, opts)
		})
}

// downloadTaskWithChunk keeps retry, cache and publication handling shared while
// allowing the external range download to be supplied for one invocation.
func (stream *Stream) downloadTaskWithChunk(numTask int, task *Task, offset, contentEnd int64, maxWait int, downloadChunk func(context.Context, telegram.MessageMedia, int64, int64, int, *telegram.DownloadOptions) ([]byte, string, error)) bool {
	defer task.Budget.Close()
	budgetCtx := task.Budget.Context()
	chunkSize := stream.ChunkSize
	cacheKey := stream.mediaCacheKey()
	// 尝试下载该分片
	// 越靠近文件开头或结尾, 给予更多重试次数（先乘后除, 避免整数除法截断导致条件恒真）
	maxCount := 3
	if task.ContentStart < int64(1048576) || (contentEnd > 0 && (contentEnd-task.ContentEnd)*1000/contentEnd < 2) {
		maxCount = 6
	}

	for num := 1; num <= maxCount; num++ {
		if err := budgetCtx.Err(); err != nil {
			task.Error = streamTaskError(budgetCtx, err)
			close(task.Content)
			return false
		}
		// 从缓存读取
		found := stream.handleCache(task, cacheKey, offset, contentEnd)
		if found {
			task.Done = true
			break
		}
		// Cancellation may arrive while the cache mutex is contended.
		if err := budgetCtx.Err(); err != nil {
			task.Error = streamTaskError(budgetCtx, err)
			close(task.Content)
			return false
		}

		// 等待全局 FloodWait；其他 worker 可能在睡眠期间延长截止时间。
		for waitUntil := infos.WaitUntil.Load(); waitUntil > 0; waitUntil = infos.WaitUntil.Load() {
			remaining := time.Until(time.Unix(waitUntil, 0))
			if remaining <= 0 {
				break
			}
			if infos.Conf.Load().DeBUG {
				log.Printf("request_id=%s 协程%d: 检测到FloodWait, 等待 %.2f 秒", stream.RequestID, numTask, remaining.Seconds())
			}
			timer := time.NewTimer(remaining)
			select {
			case <-budgetCtx.Done():
				timer.Stop()
				task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
				close(task.Content)
				return false
			case <-timer.C:
				// Re-read WaitUntil: another worker may have extended it.
			}
			if err := budgetCtx.Err(); err != nil {
				task.Error = streamTaskError(budgetCtx, err)
				close(task.Content)
				return false
			}
		}

		version := stream.Version.Load()
		stream.Mutex.Lock()
		src := *stream.Src
		stream.Mutex.Unlock()

		// 调用 Gogram 接口从 Telegram 下载特定范围的文件块
		// 首次尝试给更长超时，容忍冷启动 TCP 连接重建 + TLS + MTProto 认证
		timeout := 8 * time.Second

		// 新版 gogram 将尾块长度按 1KB 对齐，必须启用 precise，避免 LIMIT_INVALID。
		content, fileName, err := downloadChunk(budgetCtx, src, task.ContentStart, task.ContentEnd+1, int(chunkSize), &telegram.DownloadOptions{RequestTimeout: timeout})
		if err := budgetCtx.Err(); err != nil {
			task.Error = streamTaskError(budgetCtx, err)
			close(task.Content)
			return false
		}
		if err != nil {
			errStr := strings.ToLower(err.Error())
			switch {
			// 如果 context 已经关闭（手动取消或整体超时），则彻底停止任务
			case budgetCtx.Err() != nil, errors.Is(err, context.Canceled):
				task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
				close(task.Content)
				return false
			case errors.Is(err, telegram.ErrWorkerTCPDead):
				// 该协程专属连接池的连接已断开：销毁当前池, 强制下一次循环重建新连接后重试。
				// 下载连接与主客户端相互隔离, 不需要也不应该唤醒/重建主连接。
				if pool := stream.Pools[numTask-1]; pool != nil {
					pool.Close()
					stream.Pools[numTask-1] = nil
				}
				if num == maxCount {
					task.Error = err
					close(task.Content)
					return false
				}
				backoffMs := 500 * num
				if backoffMs > 3000 {
					backoffMs = 3000
				}
				backoff := time.Duration(backoffMs) * time.Millisecond
				log.Printf("request_id=%s 协程%d: TCP连接断开 %d/%d, 等待 %.2f 秒后重试", stream.RequestID, numTask, num, maxCount, backoff.Seconds())
				timer := time.NewTimer(backoff)
				select {
				case <-budgetCtx.Done():
					timer.Stop() // 取消时显式停止并释放定时器资源
					task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
					close(task.Content)
					return false
				case <-timer.C:
					// 等待时间结束，定时器自然释放
					continue
				}
			case telegram.MatchError(err, "FILE_REFERENCE_EXPIRED"):
				// 如果报错文件引用过期, 则调用 refresh 重新获取消息并更新引用
				if infos.Conf.Load().DeBUG {
					log.Printf("request_id=%s 文件引用已过期: cid=%d, mid=%d, version=%d, name=%q, numTask=%d", stream.RequestID, stream.CID, stream.MID, version, fileName, numTask)
				}
				if err := stream.refresh(numTask, version, budgetCtx); err != nil {
					task.Error = err
					close(task.Content)
					return false
				}
				continue
			case strings.Contains(errStr, "deadline exceeded") ||
				strings.Contains(errStr, "initialize worker: timeout") ||
				strings.Contains(errStr, "get worker: timeout"):
				// 渐进重试间隔：500ms, 1s, 1.5s, 2s...
				backoffMs := 500 * num
				if backoffMs > 3000 {
					backoffMs = 3000
				}
				backoff := time.Duration(backoffMs) * time.Millisecond
				log.Printf("request_id=%s 协程%d: TCP连接超时 %d/%d, 错误: %v, 等待 %.2f 秒后重试", stream.RequestID, numTask, num, maxCount, err, backoff.Seconds())
				timer := time.NewTimer(backoff)
				select {
				case <-budgetCtx.Done():
					timer.Stop() // 取消时显式停止并释放定时器资源
					task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
					close(task.Content)
					return false
				case <-timer.C:
					// 等待时间结束，定时器自然释放
				}
				if maxWait > 0 {
					maxWait--
					num-- // 抵消 for 循环的 num++, 不计入重试次数
				}
				continue
			default:
				if wait, flood := infos.handleFloodWait(errStr); flood {
					waitDuration := floodWaitDuration(wait)
					if infos.Conf.Load().DeBUG {
						log.Printf("request_id=%s 协程%d: 访问太过频繁, 等待 %d 秒后重试", stream.RequestID, numTask, int64(waitDuration/time.Second))
					}
					infos.advanceWaitUntil(wait)
					timer := time.NewTimer(waitDuration)
					select {
					case <-budgetCtx.Done():
						timer.Stop() // 取消时显式停止并释放定时器资源
						task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
						close(task.Content)
						return false
					case <-timer.C:
						// 等待时间结束，定时器自然释放
					}
					if maxWait > 0 {
						maxWait--
						num-- // FloodWait uses the extra wait allowance, not the remaining network attempts.
					}
					continue
				} else {
					if num < maxCount {
						backoffMs := 500 * num
						if backoffMs > 3000 {
							backoffMs = 3000
						}
						backoff := time.Duration(backoffMs) * time.Millisecond
						log.Printf("request_id=%s 协程%d: 网络错误重试 %d/%d, 等待 %.2f 秒后重试. 错误: %+v", stream.RequestID, numTask, num, maxCount, backoff.Seconds(), err)
						timer := time.NewTimer(backoff)
						select {
						case <-budgetCtx.Done():
							timer.Stop() // 取消时显式停止并释放定时器资源
							task.Error = streamTaskError(budgetCtx, errors.New("已取消下载任务"))
							close(task.Content)
							return false
						case <-timer.C:
							// 等待时间结束，定时器自然释放
						}
						continue
					} else {
						task.Error = err
						close(task.Content)
						return false
					}
				}
			}
		}

		// 缓存
		if cacheKey != "" && stream.HeadSize > 0 && stream.TailSize > 0 {
			infos.Mutex.Lock()
			if err := budgetCtx.Err(); err != nil {
				infos.Mutex.Unlock()
				task.Error = streamTaskError(budgetCtx, err)
				close(task.Content)
				return false
			}
			switch {
			case task.ContentStart <= stream.HeadSize && task.ContentEnd <= stream.HeadSize:
				if values, ok := infos.HeadCache[cacheKey]; ok {
					values.Time = time.Now() // 指针类型，直接修改即生效
					found := false
					for _, c := range values.Contents {
						if c.Start == task.ContentStart && c.End == task.ContentEnd {
							found = true
							break
						}
					}
					if !found {
						// maxChunks = HeadSize / ChunkSize, 即头部最多能存几个分片
						maxChunks := int((stream.HeadSize+stream.ChunkSize-1)/stream.ChunkSize) + 1
						lenContents := len(values.Contents)
						if lenContents >= maxChunks {
							// 淡出策略：保留靠近文件头的分片, 删除 Start 最大的（距开头最远、最冗余）
							maxNum := 0
							for num := 1; num < lenContents; num++ {
								if values.Contents[num].Start > values.Contents[maxNum].Start {
									maxNum = num
								}
							}
							values.Contents[maxNum] = values.Contents[lenContents-1]
							values.Contents[lenContents-1] = MediaContent{}
							values.Contents = values.Contents[:lenContents-1]
						}
						values.Contents = append(values.Contents, MediaContent{
							Start:   task.ContentStart,
							End:     task.ContentEnd,
							Content: content,
						})
					}
				}
			case task.ContentStart >= stream.ContentSize-stream.TailSize:
				if values, ok := infos.TailCache[cacheKey]; ok {
					values.Time = time.Now() // 指针类型，直接修改即生效
					found := false
					for _, c := range values.Contents {
						if c.Start == task.ContentStart && c.End == task.ContentEnd {
							found = true
							break
						}
					}
					if !found {
						// maxChunks = TailSize / ChunkSize, 即尾部最多能存几个分片
						maxChunks := int((stream.TailSize+stream.ChunkSize-1)/stream.ChunkSize) + 1
						lenContents := len(values.Contents)
						if lenContents >= maxChunks {
							// 淡出策略：保留靠近文件尾的分片, 删除 Start 最小的（距结尾最远、最冗余）
							minNum := 0
							for num := 1; num < lenContents; num++ {
								if values.Contents[num].Start < values.Contents[minNum].Start {
									minNum = num
								}
							}
							values.Contents[minNum] = values.Contents[lenContents-1]
							values.Contents[lenContents-1] = MediaContent{}
							values.Contents = values.Contents[:lenContents-1]
						}
						values.Contents = append(values.Contents, MediaContent{
							Start:   task.ContentStart,
							End:     task.ContentEnd,
							Content: content,
						})
					}
				}
			}
			infos.Mutex.Unlock()
		}

		if err := budgetCtx.Err(); err != nil {
			task.Error = streamTaskError(budgetCtx, err)
			close(task.Content)
			return false
		}
		task.handleContent(content, offset, contentEnd)
		task.Done = true
		break
	}

	// 检查循环退出后是否成功
	if !task.Done && task.Error == nil {
		task.Error = fmt.Errorf("下载失败, 已达最大重试次数: %d", maxCount)
		close(task.Content)
		return false
	}
	return true
}

// clean 停止该流。每个任务只向容量为 1 的 Content 发送一次，取消后无需清空管道；
// 阻塞的任务生产者通过 Ctx.Done 退出，各自 defer 负责释放连接池。
func (stream *Stream) clean() {
	if stream.Cancel != nil {
		stream.Cancel()
	}
}

// refresh 重新从 Telegram 获取消息以更新文件引用 (file_reference)
// 分布式锁/互斥锁确保并发情况下只刷新一次
func (stream *Stream) refresh(numTask int, version int64, contexts ...context.Context) (err error) {
	ctx := stream.Ctx
	if len(contexts) > 0 && contexts[0] != nil {
		ctx = contexts[0]
	}
	return stream.refreshWithMessages(numTask, version, ctx, func(ctx context.Context) ([]telegram.NewMessage, error) {
		return stream.Client.GetMessages(stream.CID, &telegram.SearchOption{
			IDs:     []int32{stream.MID},
			Context: ctx,
		})
	})
}

// refreshWithMessages keeps RPC latency outside the media lock. The gate is
// stream-local; canceling one waiting chunk never cancels the active lookup.
func (stream *Stream) refreshWithMessages(numTask int, version int64, ctx context.Context, fetch func(context.Context) ([]telegram.NewMessage, error)) error {
	if err := ctx.Err(); err != nil {
		return streamTaskError(ctx, err)
	}
	select {
	case <-ctx.Done():
		return streamTaskError(ctx, ctx.Err())
	case stream.RefreshGate <- struct{}{}:
	}
	defer func() { <-stream.RefreshGate }()

	stream.Mutex.Lock()
	if err := ctx.Err(); err != nil {
		stream.Mutex.Unlock()
		return streamTaskError(ctx, err)
	}
	if stream.Error != nil {
		err := stream.Error
		stream.Mutex.Unlock()
		return err
	}
	if version != stream.Version.Load() {
		stream.Mutex.Unlock()
		return nil
	}
	stream.Mutex.Unlock()

	ms, err := fetch(ctx)
	if ctx.Err() != nil {
		return streamTaskError(ctx, ctx.Err())
	}
	if err != nil {
		// A query error belongs to this attempt. Another chunk with time left
		// can retry; only invalid or changed media makes the stream terminal.
		return err
	}

	stream.Mutex.Lock()
	defer stream.Mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return streamTaskError(ctx, err)
	}
	if stream.Error != nil {
		return stream.Error
	}
	if version != stream.Version.Load() {
		return nil
	}
	if err := stream.setRefreshedMessages(ms, ctx); err != nil {
		if ctx.Err() != nil {
			return streamTaskError(ctx, ctx.Err())
		}
		stream.Error = err
		return err
	}
	if infos.Conf.Load().DeBUG {
		log.Printf("request_id=%s 文件引用已刷新: cid=%d, mid=%d, numTask=%d, version=%d, newVersion=%d", stream.RequestID, stream.CID, stream.MID, numTask, version, stream.Version.Load())
	}
	return nil
}

// handlePool 返回该协程专属的长连接池，首次调用时懒初始化。
// 每个工作协程使用独立的 slot（Pools[numTask-1]），无需加锁。
// 若初始化失败则返回 nil，DownloadChunk 自动回退至临时 pool 模式。
func (stream *Stream) handlePool(numTask int, src telegram.MessageMedia, contexts ...context.Context) *telegram.WorkerPool {
	ctx := stream.Ctx
	if len(contexts) > 0 && contexts[0] != nil {
		ctx = contexts[0]
	}
	idx := numTask - 1
	// 快速路径：无锁检查，每个协程只读写自己的 slot
	if stream.Pools[idx] != nil {
		return stream.Pools[idx]
	}
	_, dc, _, _, err := telegram.GetFileLocation(src)
	if err != nil {
		log.Printf("request_id=%s 无法解析文件 DC: %+v, 回退临时连接", stream.RequestID, err)
		return nil
	}
	if dc == 0 {
		dc = int32(stream.Client.GetDC())
	}
	pool, err := stream.Client.NewDownloadPool(dc, ctx)
	if err != nil {
		log.Printf("request_id=%s 协程%d 初始化 DC%d 连接池失败: %+v, 回退临时连接", stream.RequestID, numTask, dc, err)
		return nil
	}
	stream.Pools[idx] = pool
	if infos.Conf.Load().DeBUG {
		log.Printf("request_id=%s 协程%d 初始化连接池成功: DC%d, cid=%d, mid=%d", stream.RequestID, numTask, dc, stream.CID, stream.MID)
	}
	return stream.Pools[idx]
}

func (task *Task) handleContent(content []byte, offset, contentEnd int64) {
	// 根据初始偏移量截取内容
	if int64(len(content)) > offset {
		content = content[offset:]
	} else {
		content = nil
	}
	actualStart := task.ContentStart + offset

	// 裁剪末尾：最后一个分片可能超出实际请求范围（contentEnd）,
	// 防止写入 HTTP 响应时超过声明的 Content-Length
	if task.ContentEnd > contentEnd {
		wantedLen := contentEnd - actualStart + 1
		if wantedLen > 0 && int64(len(content)) > wantedLen {
			content = content[:wantedLen]
		}
		task.ContentEnd = contentEnd
	}
	task.Content <- content
	close(task.Content) // 唤醒等待此分片的协程
}

func (stream *Stream) handleCache(task *Task, cacheKey string, offset, contentEnd int64) (found bool) {
	if cacheKey == "" {
		return false
	}
	infos.Mutex.Lock()
	defer infos.Mutex.Unlock()
	ctx := stream.Ctx
	if task.Budget != nil {
		ctx = task.Budget.Context()
	}
	if ctx.Err() != nil {
		return false
	}
	// 从缓存读取
	switch {
	case task.ContentStart <= stream.HeadSize && task.ContentEnd <= stream.HeadSize:
		if values, ok := infos.HeadCache[cacheKey]; ok {
			for i, value := range values.Contents {
				if value.Start == task.ContentStart && value.End == task.ContentEnd {
					expected := min(task.ContentEnd, stream.ContentSize-1) - task.ContentStart + 1
					if expected <= 0 || int64(len(value.Content)) != expected {
						copy(values.Contents[i:], values.Contents[i+1:])
						last := len(values.Contents) - 1
						values.Contents[last] = MediaContent{}
						values.Contents = values.Contents[:last]
						return false
					}
					values.Time = time.Now()
					if infos.Conf.Load().DeBUG {
						log.Printf("request_id=%s 命中头部缓存: cid=%d, mid=%d, name=%q, start=%d, end=%d", stream.RequestID, stream.CID, stream.MID, stream.FileName, task.ContentStart, task.ContentEnd)
					}
					task.handleContent(value.Content, offset, contentEnd)
					return true
				}
			}
		} else {
			if !evictOldestMediaCache(infos.HeadCache, infos.MaxMedia, "头部") {
				return false
			}
			contents := make([]MediaContent, 0, int(stream.HeadSize/stream.ChunkSize))
			infos.HeadCache[cacheKey] = &MediaCache{Contents: contents, Time: time.Now()}
			if infos.Conf.Load().DeBUG {
				log.Printf("request_id=%s 头部缓存已初始化: cid=%d, mid=%d", stream.RequestID, stream.CID, stream.MID)
			}
			return false
		}
	case task.ContentStart >= stream.ContentSize-stream.TailSize:
		if values, ok := infos.TailCache[cacheKey]; ok {
			for i, value := range values.Contents {
				if value.Start == task.ContentStart && value.End == task.ContentEnd {
					expected := min(task.ContentEnd, stream.ContentSize-1) - task.ContentStart + 1
					if expected <= 0 || int64(len(value.Content)) != expected {
						copy(values.Contents[i:], values.Contents[i+1:])
						last := len(values.Contents) - 1
						values.Contents[last] = MediaContent{}
						values.Contents = values.Contents[:last]
						return false
					}
					values.Time = time.Now()
					if infos.Conf.Load().DeBUG {
						log.Printf("request_id=%s 命中尾部缓存: cid=%d, mid=%d, name=%q, start=%d, end=%d", stream.RequestID, stream.CID, stream.MID, stream.FileName, task.ContentStart, task.ContentEnd)
					}
					task.handleContent(value.Content, offset, contentEnd)
					return true
				}
			}
		} else {
			if !evictOldestMediaCache(infos.TailCache, infos.MaxMedia, "尾部") {
				return false
			}
			contents := make([]MediaContent, 0, int(stream.TailSize/stream.ChunkSize))
			infos.TailCache[cacheKey] = &MediaCache{Contents: contents, Time: time.Now()}
			if infos.Conf.Load().DeBUG {
				log.Printf("request_id=%s 尾部缓存已初始化: cid=%d, mid=%d", stream.RequestID, stream.CID, stream.MID)
			}
			return false
		}
	}
	return false
}
