package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xAmarnath/gogram/telegram"
)

// startBot 创建并连接 Bot 客户端, 注册消息处理器并设置命令菜单
func (infos *Infos) startBot() (err error) {
	conf := infos.Conf.Load()
	botID := strconv.FormatInt(infos.BotID, 10)
	if botID != "" && botID != "0" {
		cleanFiles(CleanRealm{ID: botID, Cate: "bot", Realm: "cache", Filter: true})
	}

	client, err := openTelegramClient(botConf("bot"), telegram.NewClient, func(client *telegram.Client) error {
		if err := client.Connect(); err != nil {
			return fmt.Errorf("连接 Bot: %w", err)
		}
		if err := client.LoginBot(conf.BotToken); err != nil {
			return fmt.Errorf("登录 Bot: %w", err)
		}
		return nil
	})
	if err != nil {
		log.Printf("启动 Bot 失败: %+v", err)
		return err
	}
	published := false
	defer releaseClient(func() error { return closeTelegramClient(client) }, &published)

	// Cache the bot username before handlers run; addressed commands must not
	// trigger a metadata RPC or react to commands meant for another bot.
	if me := client.Me(); me != nil {
		infos.BotUsername = me.Username
	}
	// 注册 Bot 命令处理函数
	client.On(telegram.OnMessage, handleBotCommand)

	// 启动一个协程并发设置 Bot 的命令列表, 不影响主流程
	safeGo(func() {
		// 先清空默认的命令列表, 确保没有权限的用户什么也看不到
		_, err := client.SetBotCommands([]*telegram.BotCommand{}, botCommandScope(nil), "")
		if err != nil {
			log.Printf("清空默认命令失败: %+v", err)
		}

		userID, err := client.ResolvePeer(conf.UserID)
		if err != nil {
			log.Printf("解析用户 ID 失败: %v", err)
			return
		}
		commands := []*telegram.BotCommand{
			{
				Command:     "qr",
				Description: "获取登录二维码",
			},
			{
				Command:     "phone",
				Description: "输入手机号登录",
			},
			{
				Command:     "code",
				Description: "输入验证码登录(需混入非数字字符)",
			},
			{
				Command:     "pass",
				Description: "输入2FA密码登录",
			},
		}
		commonCommands := []*telegram.BotCommand{
			{
				Command:     "dc",
				Description: "设置客户端默认DC",
			},
			{
				Command:     "allow",
				Description: "添加白名单",
			},
			{
				Command:     "disallow",
				Description: "移除白名单",
			},
			{
				Command:     "add",
				Description: "添加搜索频道",
			},
			{
				Command:     "del",
				Description: "移除搜索频道",
			},
			{
				Command:     "addrule",
				Description: "添加关键词规则",
			},
			{
				Command:     "delrule",
				Description: "移除关键词规则",
			},
			{
				Command:     "list",
				Description: "列出搜索频道、白名单、关键词规则",
			},
			{
				Command:     "info",
				Description: "获取程序运行信息",
			},
			{
				Command:     "size",
				Description: "设置程序缓存大小",
			},
			{
				Command:     "site",
				Description: "设置反代域名",
			},
			{
				Command:     "port",
				Description: "设置HTTP服务端口",
			},
			{
				Command:     "proxy",
				Description: "设置代理",
			},
			{
				Command:     "check",
				Description: "查找HASH对应的用户信息",
			},
			{
				Command:     "workers",
				Description: "设置并发数",
			},
			{
				Command:     "channel",
				Description: "设置绑定频道",
			},
			{
				Command:     "password",
				Description: "设置接口访问密码",
			},
		}
		commands = append(commands, commonCommands...)

		_, err = client.SetBotCommands(commands, botCommandScope(&userID), "")
		if err != nil {
			log.Printf("设置 Bot 超级管理员命令失败: %+v", err)
			return
		}

		for _, adminID := range conf.AdminIDs {
			if adminID == conf.UserID {
				continue
			}
			userID, err := client.ResolvePeer(adminID)
			if err != nil {
				log.Printf("解析用户 ID 失败: %+v", err)
				continue
			}
			_, err = client.SetBotCommands(commonCommands, botCommandScope(&userID), "")
			if err != nil {
				log.Printf("设置 Bot 管理员命令失败: %+v", err)
				continue
			}
		}
	})

	if conf.DeBUG {
		log.Printf("Bot 启动成功")
	}

	infos.BotClient.Store(client)
	published = true
	return nil
}

func releaseClient(disconnect func() error, published *bool) {
	if !*published {
		_ = disconnect()
	}
}

// userBotClient 创建并连接 UserBot 客户端（不执行登录, 仅建立连接）
func (infos *Infos) userBotClient() error {
	return infos.ensureUserClient(func() (*telegram.Client, error) {
		appConf := infos.Conf.Load()
		// 清理缓存
		userID := strconv.FormatInt(appConf.UserID, 10)
		if userID != "" && userID != "0" {
			cleanFiles(CleanRealm{ID: userID, Cate: "user", Realm: "cache", Filter: true})
		}

		clientConf := botConf("user")
		if appConf.DC != 0 {
			clientConf.DataCenter = appConf.DC
		}

		client, err := openTelegramClient(clientConf, telegram.NewClient, func(client *telegram.Client) error {
			return client.Connect()
		})
		if err != nil {
			log.Printf("创建或连接 UserBot 失败: %+v", err)
			return nil, err
		}

		return client, nil
	})
}

// startUserBot 发起手机号登录流程
func (infos *Infos) startUserBot(phone string) (err error) {
	// 用独立的 LoginMu 序列化整个登录流程: Status 在回调触发前仍是 0,
	// 仅靠状态检查无法拦截窗口期内并发到达的第二条 /phone, 会同时发起两个 Login
	if !infos.LoMu.TryLock() {
		err = errors.New("已有登录流程正在进行")
		log.Printf("UserBot 登录失败: %+v", err)
		return err
	}

	switch infos.Status.Load() {
	case 1, 2:
		// 正在进行验证码或密码输入状态, 不允许重复发起
		infos.LoMu.Unlock()
		err = errors.New("已有登录流程正在进行")
		log.Printf("UserBot 登录失败: %+v", err)
		return err
	case 3:
		// 已登录状态, 若客户端实例丢失则尝试重建
		infos.LoMu.Unlock()
		if infos.UserClient.Load() == nil {
			if err := infos.userBotClient(); err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				infos.failedUserClientCreation()
				return err
			}
		}
		return nil
	default:
		// 未登录状态, 开始新的登录流程
		if infos.UserClient.Load() == nil {
			if err := infos.userBotClient(); err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				infos.failedUserClientCreation()
				infos.LoMu.Unlock()
				return err
			}
		}
		sendMS(nil, fmt.Sprintf("收到手机号 %s, 正在尝试发送验证码...", phone), nil, 60)

		// 在协程中执行阻塞的登录命令; LoginMu 的所有权移交给该协程,
		// 直到登录成功或失败后才释放, 期间新的登录请求会被 TryLock 拒绝
		safeGo(func() {
			defer infos.LoMu.Unlock()
			status, err := infos.UserClient.Load().Login(phone, &telegram.LoginOptions{
				CodeCallback:     infos.code, // 指定验证码回调函数
				PasswordCallback: infos.pass, // 指定二步验证回调函数
				MaxRetries:       3,
			})
			if err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				sendMS(nil, fmt.Sprintf("UserBot 登录失败: %+v", err), nil, 60)
				infos.stopUserClient(false)
				return
			}

			if status {
				if infos.Conf.Load().DeBUG {
					log.Printf("UserBot 登录成功")
				}
				if err := infos.checkStatus(); err != nil {
					log.Printf("UserBot 登录失败: %+v", err)
					return
				}
			}
		})
	}
	return nil
}

const timeoutQR = 30 * time.Second

func (infos *Infos) selectionsQR() telegram.QrOptions {
	return telegram.QrOptions{
		PasswordCallback: infos.pass,
		Timeout:          int32(timeoutQR / time.Second),
	}
}

func noteQR() string {
	return fmt.Sprintf("请使用手机 Telegram 扫描此二维码登录。二维码有效期 %d 秒, 如失效请重新发送 /qr", int(timeoutQR/time.Second))
}

func mesQRTTL() int {
	return int(timeoutQR/time.Second) + 5
}

// startUserBotQR 发起二维码登录流程
func (infos *Infos) startUserBotQR() (err error) {
	// 与 startUserBot 共用 LoginMu 序列化登录流程, 防止 /qr 与 /phone 同时发起
	if !infos.LoMu.TryLock() {
		err = errors.New("已有登录流程正在进行")
		log.Printf("UserBot 登录失败: %+v", err)
		return err
	}

	switch infos.Status.Load() {
	case 1, 2:
		infos.LoMu.Unlock()
		err = errors.New("已有登录流程正在进行")
		log.Printf("UserBot 登录失败: %+v", err)
		return err
	case 3:
		infos.LoMu.Unlock()
		if infos.UserClient.Load() == nil {
			if err := infos.userBotClient(); err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				infos.failedUserClientCreation()
				return err
			}
		}
		return nil
	default:
		infos.Status.Store(1)
		if infos.UserClient.Load() == nil {
			if err := infos.userBotClient(); err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				infos.failedUserClientCreation()
				infos.LoMu.Unlock()
				return err
			}
		}
		sendMS(nil, "正在请求登录二维码...", nil, 60)

		// 启动登录流程（会阻塞, 直到登录完成或失败）; LoginMu 所有权移交给该协程
		safeGo(func() {
			defer infos.LoMu.Unlock()

			qr, err := infos.UserClient.Load().QRLogin(infos.selectionsQR())
			if err != nil {
				log.Printf("获取 QR 登录失败: %+v", err)
				// 账号开启 2FA 时 exportLoginToken 直接报 SESSION_PASSWORD_NEEDED,
				// 此时 QRLogin 返回的 qr 为 nil, 继续导出 PNG 会空指针 panic;
				// 必须终止二维码流程并引导用户改走支持密码回调的手机号登录
				if telegram.MatchError(err, "SESSION_PASSWORD_NEEDED]") {
					sendMS(nil, "账号已开启两步验证, 无法使用二维码登录, 请发送 /phone + 手机号登录", nil, 120)
				} else {
					sendMS(nil, fmt.Sprintf("获取 QR 登录失败: %+v", err), nil, 60)
				}
				infos.stopUserClient(false)
				return
			}

			if qr.Url() == "" {
				if err := infos.checkStatus(); err != nil {
					log.Printf("UserBot 登录失败: %+v", err)
				}
				return
			}

			png, err := qr.ExportAsPng()
			if err != nil {
				log.Printf("导出 QR PNG 失败: %+v", err)
				if infos.finishQR(err) {
					return
				}
			}

			src, err := infos.BotClient.Load().UploadFile(png, &telegram.UploadOptions{
				FileName: "qr.png",
			})
			if err != nil {
				log.Printf("上传 QR 文件失败: %+v", err)
				if infos.finishQR(err) {
					return
				}
			}
			sendMS(nil, src, &telegram.SendOptions{Caption: noteQR()}, mesQRTTL())
			if infos.handleQRWaitResult(qr.WaitLogin(), func(err error) {
				sendMS(nil, fmt.Sprintf("QR 登录失败: %+v", err), nil, 60)
			}) {
				return
			}

			if err := infos.checkStatus(); err != nil {
				log.Printf("UserBot 登录失败: %+v", err)
				return
			}
		})
	}

	return nil
}

// checkStatus 获取当前 UserBot 登录状态并校验 ID 是否合法
func (infos *Infos) checkStatus() error {
	return infos.checkStatusWithUser(func(client *telegram.Client) (*telegram.UserObj, error) {
		return client.GetMe()
	})
}

func (infos *Infos) checkStatusWithUser(fetch func(*telegram.Client) (*telegram.UserObj, error)) error {
	client := infos.UserClient.Load()
	if client == nil {
		return errors.New("UserBot 客户端未就绪")
	}
	me, err := fetch(client)
	return infos.applyUserStatus(client, me, err)
}

func (infos *Infos) applyUserStatus(client *telegram.Client, me *telegram.UserObj, getMeErr error) (err error) {
	// Query without the lifecycle lock, but bind every state change and any
	// session disposal to the same client that performed the identity lookup.
	infos.UserClientMu.Lock()
	if client == nil || infos.UserClient.Load() != client {
		infos.UserClientMu.Unlock()
		return errors.New("UserBot 客户端已关闭或更换")
	}
	expectedID := infos.Conf.Load().UserID
	if err = checkUser(me, getMeErr, expectedID); err != nil {
		if getMeErr != nil || me == nil {
			for {
				status := infos.Status.Load()
				if status == 3 || status == 0 || infos.Status.CompareAndSwap(status, 0) {
					break
				}
			}
			infos.UserClientMu.Unlock()
			log.Printf("获取用户信息失败: %+v", err)
			return err
		}
		infos.stopUserClientLocked(true)
		infos.UserClientMu.Unlock()
		log.Printf("登录失败: 用户ID不匹配, 期望 %d, 实际 %d", expectedID, me.ID)
		return combineErrors(err, infos.userBotClient())
	}
	infos.Status.Store(3)
	infos.UserClientMu.Unlock()

	name := me.FirstName + me.LastName
	if me.Username != "" {
		name = "@" + me.Username
	}
	src := fmt.Sprintf("登录成功! 用户: %s", name)
	log.Print(src)
	sendMS(nil, src, nil)
	return nil
}

func checkUser(me *telegram.UserObj, err error, expectedID int64) error {
	if err != nil {
		return fmt.Errorf("获取用户信息: %w", err)
	}
	if me == nil {
		return errors.New("获取用户信息为空")
	}
	if me.ID != expectedID {
		return fmt.Errorf("用户ID不匹配, 期望 %d, 实际 %d", expectedID, me.ID)
	}
	return nil
}

func combineErrors(validationErr, rebuildErr error) error {
	if rebuildErr == nil {
		return validationErr
	}
	return errors.Join(validationErr, rebuildErr)
}

func (infos *Infos) finishQR(err error) bool {
	if err == nil {
		return false
	}
	infos.stopUserClient(false)
	return true
}

func (infos *Infos) handleQRWaitResult(err error, report func(error)) bool {
	if err == nil || strings.Contains(err.Error(), "scanning again") {
		return false
	}
	report(err)
	return infos.finishQR(err)
}

// resetStatus 断开 UserBot 连接并清理 session/cache, 将状态重置为未登录
func (infos *Infos) resetStatus() {
	infos.stopUserClient(true)
}

// waitSrc 是登录流程的通用等待器: CAS 原子转移状态成功后, 通过 Bot 提示用户输入,
// 再在通道与超时之间二选一等待结果, 超时自动重置为未登录状态并返回错误
func (infos *Infos) waitSrc(from, to int32, input chan string, stateName, waitMsg, timeoutMsg string) (string, error) {
	if !infos.Status.CompareAndSwap(from, to) && infos.Status.Load() != to {
		err := fmt.Errorf("当前状态不是等待%s", stateName)
		sendMS(nil, err.Error(), nil, 60)
		return "", err
	}
	timeout := time.NewTimer(2 * time.Minute)
	defer timeout.Stop()

	sendMS(nil, waitMsg, nil, 120)
	select {
	case str := <-input:
		return str, nil
	case <-timeout.C:
		err := errors.New(timeoutMsg)
		sendMS(nil, err.Error(), nil, 60)
		infos.Status.Store(0) // 流程失败, 重置为未登录状态
		return "", err
	}
}

// code 是登录回调, 暂停协程等待用户通过 Bot 发送验证码
func (infos *Infos) code() (string, error) {
	return infos.waitSrc(0, 1, infos.Code, "验证码", "等待用户输入 /code 验证码...", "等待验证码超时")
}

// submitCode 接收用户通过 Bot 发送的验证码并写入通道
func (infos *Infos) submitCode(str string) (err error) {
	infos.Mutex.Lock()

	if infos.Status.Load() != 1 {
		infos.Mutex.Unlock()
		err = errors.New("当前状态不是等待验证码")
		return err
	}

	// 过滤非数字字符
	var sb strings.Builder
	for _, r := range str {
		if isNumber(r) {
			sb.WriteRune(r)
		}
	}

	code := sb.String()
	infos.Mutex.Unlock() // 发送前解锁，允许阻塞但不会死锁全局
	if code == "" {
		return errors.New("验证码必须包含数字")
	}

	// 非阻塞写入：缓冲容量为 1 且读取方 code() 是唯一消费者,
	// 缓冲满即代表已有未消费的验证码（重复提交/读取方已超时）, 直接拒绝,
	// 避免在无读取者的竞态下长时间占用 Bot 消息处理 goroutine,
	// 也不再用超时分支无条件重置 Status 而误伤已成功的登录流程
	select {
	case infos.Code <- code:
		return nil
	default:
		return errors.New("已有验证码等待处理, 请勿重复提交")
	}
}

// pass 是登录回调, 暂停协程等待用户通过 Bot 发送 2FA 密码
func (infos *Infos) pass() (string, error) {
	return infos.waitSrc(1, 2, infos.Pass, "2FA密码", "等待用户输入 /pass 2FA密码...", "等待2FA密码超时")
}

// submitPass 接收用户通过 Bot 发送的 2FA 密码并写入通道
func (infos *Infos) submitPass(pass string) (err error) {
	infos.Mutex.Lock()

	if infos.Status.Load() != 2 {
		infos.Mutex.Unlock()
		err = errors.New("当前状态不是等待2FA密码")
		return err
	}
	infos.Mutex.Unlock() // 发送前解锁，允许阻塞但不会死锁全局

	// 非阻塞写入：缓冲容量为 1 且读取方 pass() 是唯一消费者,
	// 缓冲满即代表已有未消费的密码（重复提交/读取方已超时）, 直接拒绝,
	// 避免在无读取者的竞态下长时间占用 Bot 消息处理 goroutine,
	// 也不再用超时分支无条件重置 Status 而误伤已成功的登录流程
	select {
	case infos.Pass <- pass:
		return nil
	default:
		return errors.New("已有2FA密码等待处理, 请勿重复提交")
	}
}

// cateClient 根据消息缓存记录的 cate ("user"/"bot") 解析出对应的客户端实例。
// 供 HTTP 处理器在拿到 handleMs 的结果后使用，取代此前直接读取共享字段 infos.Client 的做法。
func (infos *Infos) cateClient(cate string) *telegram.Client {
	if cate == "user" {
		return infos.UserClient.Load()
	}
	return infos.BotClient.Load()
}

// wakeTCP 预热连接，防止冷启动卡死
// client 由调用方显式传入（而非读取共享的 infos.Client），避免并发请求下客户端选择互相覆盖
func (infos *Infos) wakeTCP(client *telegram.Client, cate string) error {
	if client == nil {
		return errors.New("client 不能为 nil")
	}
	return infos.wakeTCPClient(client, cate)
}

type connectClient interface {
	PingContext(context.Context) (time.Duration, error)
	Reconnect(context.Context, bool) error
}

func (infos *Infos) wakeTCPClient(client connectClient, cate string) error {
	return infos.wakeTCPClientContext(context.Background(), client, cate)
}

func (infos *Infos) wakeTCPContext(ctx context.Context, client *telegram.Client, cate string) error {
	if client == nil {
		return errors.New("client 不能为 nil")
	}
	return infos.wakeTCPClientContext(ctx, client, cate)
}

// botConf 构造 Telegram 客户端所需的通用配置
func botConf(cate string) (conf telegram.ClientConfig) {
	appConf := infos.Conf.Load()
	conf = telegram.ClientConfig{
		AppID:        appConf.AppID,
		AppHash:      appConf.AppHash,
		LogLevel:     infoLevel(appConf.DeBUG),
		Session:      filepath.Join(infos.FilesPath, fmt.Sprintf("%s.session", cate)),
		Cache:        telegram.NewCache(filepath.Join(infos.FilesPath, fmt.Sprintf("%s.cache", cate))),
		CacheSenders: true,
		DeviceConfig: telegram.DeviceConfig{
			DeviceModel:   "Android",
			SystemVersion: "Android 14",
			AppVersion:    "10.14.3",
		},
		FloodHandlerContext: func(ctx context.Context, err error) bool {
			wait, _ := infos.handleFloodWait(err.Error())
			waitDuration := floodWaitDuration(wait)
			log.Printf("访问太过频繁, 等待 %d 秒后重试", int64(waitDuration/time.Second))
			infos.advanceWaitUntil(wait)

			timer := time.NewTimer(waitDuration)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-timer.C:
				return true
			}
		},
	}
	if appConf.Proxy != "" {
		proxy, err := telegram.ProxyFromURL(appConf.Proxy)
		if err == nil {
			conf.Proxy = proxy
		} else {
			log.Printf("代理地址解析失败: %v", err)
		}
	}
	return conf
}

// infoLevel 根据 DeBUG 配置返回 gogram 客户端日志级别, 便于排查导出授权等底层错误
func infoLevel(debug bool) telegram.LogLevel {
	if debug {
		return telegram.LogDebug
	}
	return telegram.LogError
}

// maxFloodWaitDuration includes the one-second retry margin.
const maxFloodWaitDuration = 24 * time.Hour

func floodWaitDuration(wait int) time.Duration {
	if wait < 0 {
		wait = 0
	} else if wait >= int(maxFloodWaitDuration/time.Second)-1 {
		return maxFloodWaitDuration
	}
	return time.Duration(wait+1) * time.Second
}

// handleFloodWait 解析错误文本中的 FLOOD_WAIT 等待秒数; matched 表示正则是否命中（即应视为 Flood 处理）
func (infos *Infos) handleFloodWait(errSrc string) (wait int, matched bool) {
	wait = 3
	errSrc = strings.ToUpper(errSrc)
	matches := infos.Rex.FindStringSubmatch(errSrc)
	matched = len(matches) > 1
	if matched {
		for _, match := range matches[1:] {
			if match != "" {
				maxWaitSeconds := int(maxFloodWaitDuration/time.Second) - 1
				if value, err := strconv.Atoi(match); err == nil && value <= maxWaitSeconds {
					wait = value
				} else {
					wait = maxWaitSeconds
				}
				break
			}
		}
	} else {
		log.Printf("错误信息不是 FLOOD WAIT: %s", errSrc)
	}
	return wait, matched
}

// advanceWaitUntil 只增不减地推进全局 FloodWait 截止时间, 避免后续短等待覆盖仍在生效的长等待
func (infos *Infos) advanceWaitUntil(wait int) {
	waitUntil := time.Now().Add(floodWaitDuration(wait))
	infos.advanceWaitUntilUnix(waitUntil.Unix())
}

func (infos *Infos) advanceWaitUntilUnix(candidate int64) {
	for {
		current := infos.WaitUntil.Load()
		if candidate <= current || infos.WaitUntil.CompareAndSwap(current, candidate) {
			return
		}
	}
}

// list
func (infos *Infos) list(channel string, page, limit int, offset int32, filter int64, reverse bool, ctx context.Context) (items Items, err error) {
	return infos.listWithMessages(channel, page, limit, offset, filter, reverse, ctx, infos.handleMs)
}

func (infos *Infos) listWithMessages(channel string, page, limit int, offset int32, filter int64, reverse bool, ctx context.Context, fetch func(HandleMs) (*MsCache, error)) (items Items, err error) {
	return infos.listWithMessagesAndGroup(channel, page, limit, offset, filter, reverse, ctx, fetch,
		func(ctx context.Context, client *telegram.Client, peer any, mid int32) ([]telegram.NewMessage, error) {
			return client.GetMediaGroupContext(ctx, peer, mid)
		})
}

func (infos *Infos) listWithMessagesAndGroup(channel string, page, limit int, offset int32, filter int64, reverse bool, ctx context.Context, fetch func(HandleMs) (*MsCache, error), getMediaGroup func(context.Context, *telegram.Client, any, int32) ([]telegram.NewMessage, error)) (items Items, err error) {
	if page < 1 {
		page = 1
	}
	if ctx == nil {
		ctx = context.Background()
	}
	restarting := page <= 1 && offset == 0
	scope := offsetScope{prefix: fmt.Sprintf("list|%s|%d|", channel, limit)}
	offset, ticket := beginOffsetRequest(scope, page, offset, restarting)
	defer endOffsetRequest(ticket)
	// Expired cursors retain the existing offset-zero fallback.
	channelInfo, err := infos.handleChannelContext(ctx, channel)
	if err != nil {
		return items, err
	}

	params := HandleMs{
		CID:      channelInfo.CID,
		OffsetID: offset,
		Limit:    limit,
		Filter:   &telegram.InputMessagesFilterPhotoVideo{},
		Ctx:      ctx,
		Cate:     "user",
	}

	msCache, err := fetch(params)
	if ctx.Err() != nil {
		return items, ctx.Err()
	}
	var ms []telegram.NewMessage
	if err == nil {
		ms = msCache.load()
	} else if !errors.Is(err, errNoMessages) {
		return items, err
	}

	lenMs := len(ms)
	items.Item = make([]Item, 0, lenMs)
	var nextOffset int32
	var tailGroup int64
	if lenMs > 0 {
		items.HasMore = lenMs == limit
		tail := ms[lenMs-1]
		nextOffset = tail.ID
		if tail.Message != nil {
			tailGroup = tail.Message.GroupedID
		}
	}
	mids := make(map[int32]bool)
	type albumKey struct {
		chatID  int64
		groupID int64
	}
	expandedAlbums := make(map[albumKey]struct{})
	maxNum := len(ms) - 1
	TCPDead := false
	for num, m := range ms {
		if ctx.Err() != nil {
			return items, ctx.Err()
		}
		if value, ok := mids[m.ID]; ok && value {
			continue
		}

		groupBoundary := m.Message != nil && m.Message.GroupedID != 0 && (num == 0 || num == maxNum)
		downloadable := hasDownloadableFile(m)
		if !downloadable && !groupBoundary {
			continue
		}

		if downloadable && !groupBoundary && isVideoFile(m.File.Ext) && m.File.Size < filter {
			continue
		}

		if items.Channel == "" {
			if m.Channel != nil {
				items.Channel = strings.TrimSpace(m.Channel.Title)
			} else if m.Chat != nil {
				items.Channel = strings.TrimSpace(m.Chat.Title)
			}
		}

		if (num == 0 || num == maxNum) && m.Message != nil && m.Message.GroupedID != 0 {
			key := albumKey{chatID: m.ChatID(), groupID: m.Message.GroupedID}
			if _, expanded := expandedAlbums[key]; expanded {
				if downloadable && !(offset > 0 && m.ID >= offset) && (!isVideoFile(m.File.Ext) || m.File.Size >= filter) && !mids[m.ID] {
					mids[m.ID] = true
					items.Item = append(items.Item, handleItem(m))
				}
				continue
			}
			medias := []telegram.NewMessage{m}
			if m.Client != nil {
				expandedAlbums[key] = struct{}{}
				group, err := getMediaGroup(ctx, m.Client, m.Peer, m.ID)
				if err != nil {
					if ctx != nil && ctx.Err() != nil {
						return items, ctx.Err()
					}
					log.Printf("提取媒体组错误: %+v", err)
					TCPDead = true
				} else if len(group) > 0 {
					medias = group
				}
			}
			for _, media := range medias {
				if tailGroup != 0 && media.Message != nil && media.Message.GroupedID == tailGroup && media.ID > 0 && media.ID < nextOffset {
					nextOffset = media.ID
				}
				if !hasDownloadableFile(media) || (offset > 0 && media.ID >= offset) || mids[media.ID] {
					continue
				}
				if isVideoFile(media.File.Ext) && media.File.Size < filter {
					continue
				}
				mids[media.ID] = true
				items.Item = append(items.Item, handleItem(media))
			}
		} else {
			mids[m.ID] = true
			item := handleItem(m)
			items.Item = append(items.Item, item)
		}
	}

	sortItems(items.Item, reverse)
	items.ID = channel
	if ctx.Err() != nil {
		return items, ctx.Err()
	}
	if restarting || items.HasMore {
		if err := publishOffsets(ctx, ticket, page+1, nextOffset, items.HasMore); err != nil {
			return items, err
		}
	}

	if TCPDead {
		safeGo(func() {
			status := infos.connectStat("user")
			status.fail(infos.UserClient.Load())
			if status.TCPDead.Load() {
				if err := infos.wakeTCP(infos.UserClient.Load(), "user"); err != nil {
					log.Printf("TCP 重连失败: %+v", err)
				} else if infos.Conf.Load().DeBUG {
					log.Print("TCP 重连成功")
				}
			}
		})
	}
	return items, nil
}

// search 在指定频道中搜索关键词并返回匹配的媒体文件列表
func (infos *Infos) search(channel, keywords string, page, limit int, offset int32, filter int64, reverse bool, ctx context.Context) (items Items, err error) {
	return infos.searchWithMessages(channel, keywords, page, limit, offset, filter, reverse, ctx, infos.handleMs)
}

func (infos *Infos) searchWithMessages(channel, keywords string, page, limit int, offset int32, filter int64, reverse bool, ctx context.Context, fetch func(HandleMs) (*MsCache, error)) (items Items, err error) {
	if page < 1 {
		page = 1
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Escape both fields so a literal | cannot be mistaken for a key separator.
	scope := offsetScope{prefix: fmt.Sprintf("search|%s|%s|%d|", url.QueryEscape(channel), url.QueryEscape(keywords), limit)}
	restarting := page <= 1 && offset == 0
	offset, ticket := beginOffsetRequest(scope, page, offset, restarting)
	defer endOffsetRequest(ticket)
	channelInfo, err := infos.handleChannelContext(ctx, channel)
	if err != nil {
		return items, err
	}

	params := HandleMs{
		CID:      channelInfo.CID,
		OffsetID: offset,
		Limit:    limit,
		Filter:   &telegram.InputMessagesFilterPhotoVideo{},
		Ctx:      ctx,
		Words:    keywords,
		Cate:     "user",
	}

	msCache, err := fetch(params)
	if ctx.Err() != nil {
		return items, ctx.Err()
	}
	if errors.Is(err, errNoMessages) {
		if restarting {
			if err := publishOffsets(ctx, ticket, page+1, 0, false); err != nil {
				return items, err
			}
		}
		items.ID = channel
		items.Word = keywords
		items.Item = []Item{}
		return items, nil
	}
	if err != nil {
		return items, err
	}

	ms := msCache.load()
	lenMs := len(ms)
	items.Item = make([]Item, 0, lenMs)
	var nextOffset int32
	switch lenMs {
	case 0:
		if restarting {
			if err := publishOffsets(ctx, ticket, page+1, 0, false); err != nil {
				return items, err
			}
		}
		items.ID = channel
		items.Word = keywords
		return items, nil
	case limit:
		nextOffset = ms[lenMs-1].ID
		items.HasMore = true
	}

	for _, m := range ms {
		if ctx.Err() != nil {
			return items, ctx.Err()
		}
		if !hasDownloadableFile(m) {
			continue
		}

		if isVideoFile(m.File.Ext) && m.File.Size < filter {
			continue
		}

		if items.Channel == "" {
			if m.Channel != nil {
				items.Channel = strings.TrimSpace(m.Channel.Title)
			} else if m.Chat != nil {
				items.Channel = strings.TrimSpace(m.Chat.Title)
			}
		}
		items.Item = append(items.Item, handleItem(m))
	}
	items.ID = channel
	items.Word = keywords
	sortItems(items.Item, reverse)
	if ctx.Err() != nil {
		return items, ctx.Err()
	}
	if restarting || items.HasMore {
		if err := publishOffsets(ctx, ticket, page+1, nextOffset, items.HasMore); err != nil {
			return items, err
		}
	}
	return items, nil
}

// listFreshTTL 是首页列表/搜索结果的短 TTL, 保证新发布的文件能及时出现在首页,
// 同时避免每次请求都实时打 Telegram 造成的 FLOOD_WAIT 压力
const listFreshTTL = 30 * time.Second

// handleMs 根据当前网络延迟选择最佳客户端
// 返回约定: 成功时返回非 nil 的消息缓存; 失败时 err 非 nil,
// 同时 result 仍是非 nil 的空 MsCache（load 得到空切片）。
// 这样调用方即使漏检查 err, 也不会因 nil 指针 panic——见下预初始化。
func (infos *Infos) handleMs(params HandleMs) (*MsCache, error) {
	return infos.handleMsWithMessages(params, func(client *telegram.Client, peer any, options *telegram.SearchOption) ([]telegram.NewMessage, error) {
		return client.GetMessages(peer, options)
	})
}

func (infos *Infos) handleMsWithMessages(params HandleMs, fetch func(*telegram.Client, any, *telegram.SearchOption) ([]telegram.NewMessage, error)) (result *MsCache, err error) {
	if params.Ctx != nil && params.Ctx.Err() != nil {
		return &MsCache{Cate: params.Cate}, params.Ctx.Err()
	}
	debug := infos.Conf.Load().DeBUG

	// 1. 选择下载客户端
	// 注意：客户端选择结果保存在局部变量 client 中，不写回共享字段，
	// 避免并发请求下 A 请求选中的客户端被 B 请求的选择覆盖（数据竞争）
	var client *telegram.Client
	if params.Cate == "user" && infos.Status.Load() == 3 {
		client = infos.UserClient.Load()
	} else {
		params.Cate = "bot"
		client = infos.BotClient.Load()
	}

	// 预初始化命名返回值 result 为非 nil 空对象: 使下方所有错误路径
	// (wakeTCP 失败 / handleChannel 失败 / GetMessages 失败 / 空结果)
	// 都返回合法的 *MsCache, 而非 nil 指针。MsCache 零值安全:
	// load() 对空对象返回 nil 切片, 不会 panic。
	result = &MsCache{Cate: params.Cate}
	if client == nil {
		return result, errors.New("对应客户端未就绪")
	}

	stat := infos.connectStat(params.Cate)
	latenc := stat.Latenc.Load()
	duration := stat.since()

	// 2. 统一处理 TCP 链路检查与唤醒逻辑
	// 当 TCPDead 为 true 或距离上次唤醒超过 30 分钟时强制触发探活重连
	switch {
	case duration.Minutes() > 30 || stat.TCPDead.Load():
		if err = infos.wakeTCPContext(params.Ctx, client, params.Cate); err != nil {
			log.Printf("唤醒 TCP 连接失败: %+v", err)
			return result, err
		}
	case debug:
		minutes := int(duration.Minutes())
		seconds := int(duration.Seconds()) % 60
		if minutes != 0 {
			timeStr := fmt.Sprintf("%02d分%02d秒", minutes, seconds)
			timeStr = strings.TrimPrefix(timeStr, "0")
			log.Printf("TCP 链路正常, %s前唤醒, 延迟: %d毫秒", timeStr, latenc)
		} else {
			log.Printf("TCP 链路正常, %d秒前唤醒, 延迟: %d毫秒", seconds, latenc)
		}
	}

	// 3. 获取消息
	if params.Limit == 0 {
		params.Limit = 100
	}

	src := ""

	var channelInfo struct {
		value    any
		Username string
	}
	if len(params.CNames) > 0 {
		channel, err := infos.handleChannelContext(params.Ctx, params.CNames[0])
		if err != nil {
			return result, err
		}
		channelInfo.value = channel.CID
		if channel.UserName != "" {
			channelInfo.value = params.CNames[0]
		}
		channelInfo.Username = channel.UserName
		params.CID = channel.CID
		src = "name=" + channel.UserName
	} else {
		channelInfo.value = params.CID
	}

	cidStr := strconv.FormatInt(params.CID, 10)
	if src == "" {
		src = "cid=" + cidStr
	} else {
		src += ", cid=" + cidStr
	}

	if len(params.MIDs) > 0 {
		src += ", mids=["
		for _, mid := range params.MIDs {
			midStr := strconv.FormatInt(int64(mid), 10)
			src += midStr + ", "
		}
		src = strings.TrimRight(src, ", ")
		src += "]"
	}

	if params.OffsetID > 0 {
		offsetIDStr := strconv.FormatInt(int64(params.OffsetID-1), 10)
		src += ", offset=" + offsetIDStr
	}

	if params.Words != "" {
		src += ", has_keywords=true"
	}

	lenMIDs := len(params.MIDs)
	if lenMIDs > 0 && params.Limit > lenMIDs {
		params.Limit = lenMIDs
	}

	// 首页列表/搜索请求（无消息 ID、无翻页游标）属于"新鲜数据"类请求,
	// 缓存命中需接受较短的 TTL, 使新发布的文件能及时在首页出现;
	// 锚点类请求（带 MIDs/OffsetID）则保持长期命中以稳定翻页
	freshDo := lenMIDs == 0 && params.OffsetID == 0

	// 不同 Limit 的请求不能共用同一份缓存, 否则会返回条数与请求不符的结果（见 kname 说明）
	kname := messageCacheKey(params, channelInfo.Username)

	hit := false
	// Keep lookup, cancellation and recency updates under the same lock. A
	// request canceled while waiting must not consume or refresh a snapshot.
	infos.Mutex.Lock()
	if params.Ctx != nil {
		if err := params.Ctx.Err(); err != nil {
			infos.Mutex.Unlock()
			return result, err
		}
	}
	cached, ok := infos.MsCache[kname]
	if ok {
		mes := cached.load()
		if len(mes) > 0 {
			if freshDo {
				// 首页请求只接受短 TTL 内的结果, 过期即重新拉取, 保证新内容及时可见
				if time.Since(cached.Time) < listFreshTTL {
					hit = true
				}
			} else if len(mes) >= params.Limit {
				hit = true
				cached.Time = time.Now()
			}
		}
	}
	infos.Mutex.Unlock()

	if hit {
		result = cached
		if debug {
			log.Printf("命中消息缓存: cate=%s cid=%d offset=%d limit=%d query=%t", params.Cate, params.CID, params.OffsetID, params.Limit, params.Words != "")
		}
	} else {
		param := &telegram.SearchOption{
			IDs:     params.MIDs,
			Query:   params.Words,
			Limit:   int32(params.Limit),
			Offset:  params.OffsetID,
			Context: params.Ctx,
			Filter:  params.Filter,
		}
		ms, err := fetch(client, channelInfo.value, param)
		if params.Ctx != nil && params.Ctx.Err() != nil {
			return result, params.Ctx.Err()
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return result, err
			}
			// 异步尝试重连, 使后续请求到达时连接可能已恢复
			safeGo(func() {
				stat.fail(client)
				if err := infos.wakeTCP(client, params.Cate); err != nil {
					log.Printf("TCP 重连失败: %+v", err)
				} else if debug {
					log.Print("TCP 重连成功")
				}
			})
			return result, err
		}

		if len(ms) == 0 {
			err = errNoMessages
			if debug {
				log.Printf("获取消息失败: %s, count=%d, err=%+v", src, len(ms), err)
			}
			return result, err
		}
		fetched := &MsCache{Cate: params.Cate, Username: channelInfo.Username}
		fetched.setMes(ms)
		// Check cancellation under the publication lock before returning the
		// fetched snapshot or evicting another request's cached messages.
		infos.Mutex.Lock()
		if params.Ctx != nil {
			if err := params.Ctx.Err(); err != nil {
				infos.Mutex.Unlock()
				return result, err
			}
		}
		fetched.Time = time.Now()
		result = fetched
		// Cache nonempty homepages, but only full pages for anchor requests.
		if (freshDo || len(ms) == params.Limit) && evictOldestMsCache(infos.MsCache, infos.MaxMs, kname) {
			infos.MsCache[kname] = result
		}
		infos.Mutex.Unlock()
	}

	return result, nil
}

// 刷新消息, 用于异步下载完成后的缓存更新
// client 由调用方显式传入（而非读取共享的 infos.Client），避免并发请求下客户端选择互相覆盖
func (infos *Infos) refreshMs(client *telegram.Client, version int64, params HandleMs, msCache *MsCache) (telegram.NewMessage, error) {
	return infos.refreshMsWithMessages(client, version, params, msCache, func(ctx context.Context) ([]telegram.NewMessage, error) {
		return client.GetMessages(params.CID, &telegram.SearchOption{
			IDs:     params.MIDs,
			Context: ctx,
		})
	})
}

func (infos *Infos) refreshMsWithMessages(client *telegram.Client, version int64, params HandleMs, msCache *MsCache, fetch func(context.Context) ([]telegram.NewMessage, error)) (src telegram.NewMessage, err error) {
	ctx := params.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return src, err
	}
	debug := infos.Conf.Load().DeBUG

	// Keep the version check and its snapshot together, including while a
	// canceled request has been waiting for the cache lock.
	infos.Mutex.RLock()
	if err := ctx.Err(); err != nil {
		infos.Mutex.RUnlock()
		return src, err
	}
	changed := version != msCache.Version.Load()
	if changed {
		src, err = firstRefreshedMessage(msCache.load())
	}
	infos.Mutex.RUnlock()
	if changed {
		return src, err
	}

	// 网络 IO 不持有全局锁, 避免阻塞其它所有依赖 infos.Mutex 的操作
	ms, err := fetch(ctx)
	if ctx.Err() != nil {
		return src, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return src, err
		}
		safeGo(func() {
			status := infos.connectStat(params.Cate)
			status.fail(client)
			if status.TCPDead.Load() {
				if err := infos.wakeTCP(client, params.Cate); err != nil {
					log.Printf("TCP 重连失败: %+v", err)
				} else if infos.Conf.Load().DeBUG {
					log.Print("TCP 重连成功")
				}
			}
		})
		log.Printf("刷新文件引用失败: %+v", err)
		return src, err
	}
	// 回写前再次校验版本：拉取期间其它协程可能已完成刷新/回写, 此时应丢弃本次结果, 采用更新版本
	infos.Mutex.Lock()
	defer infos.Mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return src, err
	}
	if version != msCache.Version.Load() {
		return firstRefreshedMessage(msCache.load())
	}
	src, err = firstRefreshedMessage(ms)
	if err != nil {
		return src, err
	}

	msCache.setMes(ms)
	msCache.Time = time.Now()
	msCache.Version.Add(1)
	if debug {
		log.Printf("缓存数据更新, cid=%d, mids=%v, version=%d", params.CID, params.MIDs, msCache.Version.Load())
	}
	return src, nil
}

const channelIDOffset int64 = -1000000000000

// handleChannel 处理频道ID, 返回 InputPeer
func (infos *Infos) handleChannel(channel string, hash ...int64) (result ChannelInfo, err error) {
	return infos.handleChannelContext(context.Background(), channel, hash...)
}

func (infos *Infos) handleChannelContext(ctx context.Context, channel string, hash ...int64) (result ChannelInfo, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	infos.Mutex.RLock()
	cache, ok := infos.ChannelID[channel]
	infos.Mutex.RUnlock()
	if !ok {
		src := strings.TrimPrefix(channel, "@")
		if isAllNumber(src) {
			cid, err := strconv.ParseInt(src, 10, 64)
			if err != nil {
				log.Printf("频道 %s 解析失败: %+v", channel, err)
				return result, err
			}
			// Keep the Bot API channel marker for later GetMessages lookups;
			// a bare positive ID can resolve to a user instead. The peer itself
			// needs the raw channel ID, using the library's fixed offset.
			if cid < channelIDOffset {
				cid = channelIDOffset - cid
			}
			if cid <= 0 || cid > math.MaxInt64+channelIDOffset+1 {
				return result, errors.New("频道 ID 超出有效范围")
			}
			result.CID = channelIDOffset - cid
			if len(hash) > 0 && hash[0] != 0 {
				result.Hash = hash[0]
			} else {
				result.Hash = 0
			}
			result.Peer = &telegram.InputPeerChannel{
				ChannelID:  cid,
				AccessHash: result.Hash,
			}
		} else {
			client := infos.UserClient.Load()
			if client == nil {
				return result, errors.New("UserBot 客户端未就绪")
			}
			values, err := client.ResolvePeerContext(ctx, channel)
			if err != nil {
				if ctx.Err() != nil {
					return result, ctx.Err()
				}
				safeGo(func() {
					status := infos.connectStat("user")
					status.fail(client)
					if status.TCPDead.Load() {
						if err := infos.wakeTCP(client, "user"); err != nil {
							log.Printf("TCP 重连失败: %+v", err)
						} else if infos.Conf.Load().DeBUG {
							log.Print("TCP 重连成功")
						}
					}
				})
				log.Printf("频道解析失败: %+v", err)
				return result, err
			}
			result.UserName = channel
			result.Peer = values
			switch value := values.(type) {
			case *telegram.InputPeerChannel:
				// Preserve the channel marker when list/search pass only CID.
				result.CID = channelIDOffset - value.ChannelID
				result.Hash = value.AccessHash
				result.Peer = value
			case *telegram.InputPeerUser:
				// 匹配到用户（假设有 UserID）
				result.CID = value.UserID
				result.Hash = value.AccessHash
				result.Peer = value
			case *telegram.InputPeerChat:
				// 匹配到普通群
				result.CID = value.ChatID
				if len(hash) > 0 && hash[0] != 0 {
					result.Hash = hash[0]
				} else {
					result.Hash = 0
				}
				result.Peer = value
			default:
				return result, errors.New("未知或不支持的 Peer 类型")
			}
			infos.Mutex.Lock()
			if err := ctx.Err(); err != nil {
				infos.Mutex.Unlock()
				return result, err
			}
			result.Time = time.Now()
			if evictOldestChannelCache(infos.ChannelID, infos.MaxChannel, channel) {
				infos.ChannelID[channel] = &result
			}
			infos.Mutex.Unlock()
		}
	} else {
		infos.Mutex.Lock()
		if err := ctx.Err(); err != nil {
			infos.Mutex.Unlock()
			return result, err
		}
		cache.Time = time.Now()
		result = *cache
		infos.Mutex.Unlock()
		if infos.Conf.Load().DeBUG {
			log.Printf("命中频道缓存: %q", channel)
		}
	}
	return result, nil
}

// handleComments 处理评论消息，返回评论消息列表
// base 是调用方从 msCache.load() 取到的只读快照; 若需要追加评论, 会在内部先做一次拷贝,
// 绝不在共享快照的底层数组上 append。返回值 ms 可能与 base 同底（无评论场景, 零拷贝）,
// 也可能是追加了评论的新切片。
// limit 为本次希望拉取的评论条数（对应 HTTP 请求的分页大小), hasMore 表示 Telegram 一侧是否还有更多评论未拉取,
// 由"实际拉取到的原始评论条数是否达到 limit"判断——不能用追加到 ms 后的条数判断, 因为其中非媒体消息会被过滤掉。
// page 的续传方式对齐 search()：offset==0 时按频道、帖子、页号和页大小查缓存拿到真实游标，
// 不在缓存里且 page>1 说明跳页请求，直接报错（不能像 page=1 那样从头拉取）
func (infos *Infos) handleComments(mid, offset int32, page, limit int, base []telegram.NewMessage, contexts ...context.Context) ([]telegram.NewMessage, bool, error) {
	ctx := context.Background()
	if len(contexts) > 0 && contexts[0] != nil {
		ctx = contexts[0]
	}
	return infos.handleCommentsWithReplies(mid, offset, page, limit, base, ctx,
		func(ctx context.Context, client *telegram.Client, params *telegram.MessagesGetRepliesParams) (any, error) {
			return client.MakeRequest(ctx, params)
		})
}

func (infos *Infos) handleCommentsWithReplies(mid, offset int32, page, limit int, base []telegram.NewMessage, ctx context.Context, fetch func(context.Context, *telegram.Client, *telegram.MessagesGetRepliesParams) (any, error)) ([]telegram.NewMessage, bool, error) {
	if page < 1 {
		page = 1
	}
	if err := ctx.Err(); err != nil {
		return base, false, err
	}
	ms := base
	if len(ms) == 0 {
		return ms, false, errors.New("未找到消息")
	}
	if limit <= 0 {
		limit = 100
	}

	src := ms[0]
	if src.Message == nil {
		return ms, false, errors.New("消息内容无效")
	}
	identityCID, _ := conversationIdentity(src)
	cid := identityCID
	if cid < channelIDOffset {
		cid = channelIDOffset - cid
	}
	hasReplies := src.Message.Replies != nil && src.Message.Replies.ChannelID != 0
	if hasReplies {
		if src.Channel == nil {
			return ms, false, errors.New("评论锚点缺少频道信息")
		}
		expectedCID, ok := channelCID(src.Channel.ID)
		if !ok || identityCID != expectedCID {
			return ms, false, errors.New("评论锚点的频道信息不匹配")
		}
	}
	restarting := page <= 1 && offset == 0
	scope := offsetScope{prefix: fmt.Sprintf("comments|%d|%d|", cid, mid), suffix: "|" + strconv.Itoa(limit)}
	offset, ticket := beginOffsetRequest(scope, page, offset, restarting)
	defer endOffsetRequest(ticket)
	if page > 1 && offset == 0 {
		return ms, false, errors.New("未找到匹配消息")
	}

	if hasReplies {
		client := infos.UserClient.Load()
		if client == nil {
			return ms, false, errors.New("UserBot 客户端未就绪")
		}
		// A username may have moved to another peer since the anchor was
		// fetched. Keep the post ID bound to its original channel instead.
		peer := &telegram.InputPeerChannel{ChannelID: cid, AccessHash: src.Channel.AccessHash}
		if peer.AccessHash == 0 {
			resolved, err := client.ResolvePeerContext(ctx, identityCID)
			if err != nil {
				return ms, false, err
			}
			channel, ok := resolved.(*telegram.InputPeerChannel)
			if !ok || channel == nil || channel.ChannelID != cid {
				return ms, false, errors.New("评论锚点的频道解析不匹配")
			}
			peer = channel
		}
		raw, err := fetch(ctx, client, &telegram.MessagesGetRepliesParams{
			Peer:     peer,
			Limit:    int32(limit),
			OffsetID: offset,
			MsgID:    mid,
		})

		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return ms, false, err
			}
			safeGo(func() {
				status := infos.connectStat("user")
				status.fail(client)
				if status.TCPDead.Load() {
					if err := infos.wakeTCP(client, "user"); err != nil {
						log.Printf("TCP 重连失败: %+v", err)
					} else if infos.Conf.Load().DeBUG {
						log.Print("TCP 重连成功")
					}
				}
			})
			log.Printf("获取评论消息失败: cid=%d, mid=%d, err=%v", src.Channel.ID, mid, err)
			return ms, false, err
		}

		results, ok := raw.(telegram.MessagesMessages)
		if !ok {
			return ms, false, fmt.Errorf("无效的评论响应类型: %T", raw)
		}

		// 从 MessagesGetReplies 的结果中提取原始消息列表和随附的 Chats。
		// Chats 里带有讨论组的完整 AccessHash——必须在 PackMessages 之前注册进客户端缓存，
		// 否则 packMessage 内部按 PeerID 反查频道时缓存未命中，只能用 access_hash=0 现猜，
		// 导致除第一条(种子消息本身、频道信息天然已缓存)外的评论消息 Channel 解析失败/错误，
		// 使得 item.CID 缺失或不正确，播放时后端按 cid+mid 找不到对应媒体。
		var newMs []telegram.Message
		var chats []telegram.Chat
		var users []telegram.User
		switch v := results.(type) {
		case *telegram.MessagesMessagesSlice:
			newMs, chats, users = v.Messages, v.Chats, v.Users
		case *telegram.MessagesChannelMessages:
			newMs, chats, users = v.Messages, v.Chats, v.Users
		case *telegram.MessagesMessagesObj:
			newMs, chats, users = v.Messages, v.Chats, v.Users
		default:
			log.Printf("收到未知的底层具体类型: %T, %v", v, v)
		}

		if len(users) > 0 {
			if err := ctx.Err(); err != nil {
				return ms, false, err
			}
			// PackMessagesContext resolves authors through the peer cache.
			// Reuse users supplied with this reply page before any cold lookup.
			client.Cache.UpdatePeersToCache(users, nil)
		}
		return appendCommentsPageContext(ctx, client, ms, newMs, chats, mid, page, limit, ticket)
	}
	if err := ctx.Err(); err != nil {
		return ms, false, err
	}
	if restarting {
		if err := publishOffsets(ctx, ticket, page+1, 0, false); err != nil {
			return ms, false, err
		}
	}
	return ms, false, nil
}

// appendCommentsPage 合并已获取的评论页，并保持 base 快照只读。
func appendCommentsPage(client *telegram.Client, base []telegram.NewMessage, newMs []telegram.Message, chats []telegram.Chat, mid int32, page, limit int) (ms []telegram.NewMessage, hasMore bool) {
	ms, hasMore, _ = appendCommentsPageContext(context.Background(), client, base, newMs, chats, mid, page, limit, offsetTicket{})
	return ms, hasMore
}

// appendCommentsPageContext 合并已获取的评论页，发布续传游标，并保持 base 快照只读。
func appendCommentsPageContext(ctx context.Context, client *telegram.Client, base []telegram.NewMessage, newMs []telegram.Message, chats []telegram.Chat, mid int32, page, limit int, ticket offsetTicket) (ms []telegram.NewMessage, hasMore bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return base, false, err
	}
	src := base[0]
	cid := int64(0)
	if src.Channel != nil {
		cid = src.Channel.ID
	}
	if ticket.scope.prefix == "" {
		scope := offsetScope{prefix: fmt.Sprintf("comments|%d|%d|", cid, mid), suffix: "|" + strconv.Itoa(limit)}
		_, ticket = beginOffsetRequest(scope, page, 0, false)
		defer endOffsetRequest(ticket)
	}
	discussionID := src.Message.Replies.ChannelID
	var discussionChannel *telegram.Channel
	for _, ch := range chats {
		if channel, ok := ch.(*telegram.Channel); ok {
			client.Cache.UpdateChannel(channel)
			if channel.ID == discussionID {
				discussionChannel = channel
			}
		}
	}

	hasMore = len(newMs) >= limit
	ms = append([]telegram.NewMessage(nil), base...)
	packed, err := telegram.PackMessagesContext(ctx, client, newMs)
	if err != nil {
		return base, false, err
	}
	for _, nm := range packed {
		if !hasDownloadableFile(*nm) {
			continue
		}
		if nm.Channel == nil || nm.Channel.ID != discussionID {
			switch {
			case discussionChannel != nil:
				nm.Channel = discussionChannel
			case nm.Channel != nil:
				channel := *nm.Channel
				nm.Channel = &channel
				nm.Channel.ID = discussionID
				nm.Channel.Title = src.Channel.Title
				nm.Channel.Username = src.Channel.Username
				nm.Channel.AccessHash = src.Channel.AccessHash
			}
		}
		ms = append(ms, *nm)
	}

	if err := ctx.Err(); err != nil {
		return base, false, err
	}
	hasNext := hasMore && len(packed) > 0
	if ticket.restarting || hasNext {
		var nextOffset int32
		if hasNext {
			nextOffset = packed[len(packed)-1].ID
		}
		if err := publishOffsets(ctx, ticket, page+1, nextOffset, hasNext); err != nil {
			return base, false, err
		}
	}
	return ms, hasMore, nil
}

// handleLinks 处理消息媒体, 返回直链
func handleLinks(res HackLink, item Item) (link string, err error) {
	conf := infos.Conf.Load()
	params := StreamLinkParams{
		CID:   item.CID,
		MID:   item.MID,
		Cate:  "user",
		CName: item.Username,
	}

	if conf.Password != "" {
		if res.M != nil {
			// 开启密码保护时链接需要携带发送者的 hash 鉴权,
			// 频道帖子没有个人发送者(SenderID 为 0), 无法生成有效直链;
			// 不能回退用管理员 UID, 否则等于把管理员 ID 泄露给链接接收方
			if res.M.SenderID() == 0 {
				return "", errors.New("消息没有个人发送者, 无法生成带鉴权的直链")
			}
			params.Hash = infos.calculateHash(res.M.SenderID())
		} else {
			switch {
			case res.Hash != "":
				params.Hash = res.Hash
			case res.Pass != "":
				params.Key = res.Pass
			default:
				log.Print("未提供密码或哈希")
			}
		}
	}
	link, err = buildStreamLink(conf.Site, params)
	if err != nil {
		return "", err
	}
	return link, nil
}

// channelCID converts a raw channel ID into the marked Bot API form. A bare
// positive ID can be mistaken for a user, so only values that survive the
// conversion are accepted.
func channelCID(raw int64) (int64, bool) {
	if raw <= 0 || raw > math.MaxInt64+channelIDOffset+1 {
		return 0, false
	}
	return channelIDOffset - raw, true
}

// conversationIdentity prefers the typed message peer over channel metadata so
// one message keeps one identity form whether or not metadata was packed. The
// username is only reused when it belongs to that same channel.
func conversationIdentity(m telegram.NewMessage) (cid int64, username string) {
	if m.Message != nil && m.Message.PeerID != nil {
		switch peer := m.Message.PeerID.(type) {
		case *telegram.PeerChannel:
			if peer != nil {
				converted, ok := channelCID(peer.ChannelID)
				if !ok {
					return 0, ""
				}
				if m.Channel != nil && m.Channel.ID == peer.ChannelID {
					return converted, m.Channel.Username
				}
				return converted, ""
			}
			return 0, ""
		case *telegram.PeerChat:
			if peer != nil && peer.ChatID > 0 {
				return -peer.ChatID, ""
			}
			return 0, ""
		case *telegram.PeerUser:
			if peer != nil && peer.UserID > 0 {
				return peer.UserID, ""
			}
			return 0, ""
		}
	}
	if m.Channel != nil {
		if converted, ok := channelCID(m.Channel.ID); ok {
			return converted, m.Channel.Username
		}
	}
	return 0, ""
}

// handleItem 处理消息媒体, 返回 Item
func handleItem(m telegram.NewMessage) (item Item) {
	if m.File == nil {
		return item
	}
	src := strings.TrimSpace(m.Text())
	src = strings.ReplaceAll(src, "_", "-")
	src = strings.TrimSpace(src)

	var last rune
	var srcBuilder strings.Builder
	srcBuilder.Grow(len(src))
	for _, char := range src {
		if unicode.IsSpace(char) && char == last {
			continue
		}
		srcBuilder.WriteRune(char)
		last = char
	}
	src = srcBuilder.String()

	name := strings.TrimSpace(m.File.Name)
	name = strings.ReplaceAll(name, "_", "-")
	name = strings.Join(strings.Fields(name), " ")

	item.Ext = m.File.Ext
	item.Src = src
	item.Name = name
	item.Size = m.File.Size
	item.CID, item.Username = conversationIdentity(m)
	item.MID = m.ID
	if m.Message != nil {
		item.Date = m.Message.Date
		item.GID = m.Message.GroupedID
	}
	return item
}
