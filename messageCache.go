package main

import (
	"errors"
	"fmt"
	"github.com/xAmarnath/gogram/telegram"
	"strconv"
	"strings"
)

var errNoMessages = errors.New("未获取到消息")

// A newer version is useful for a download only while its anchor is media.
func firstRefreshedMessage(ms []telegram.NewMessage) (telegram.NewMessage, error) {
	if len(ms) == 0 {
		return telegram.NewMessage{}, errNoMessages
	}
	if !hasDownloadableFile(ms[0]) {
		return ms[0], errors.New("消息不包含可下载文件")
	}
	return ms[0], nil
}

// Separate IDs, pagination, query text, and filters so unrelated requests cannot
// accidentally address the same immutable message snapshot.
func messageCacheKey(params HandleMs, username string) string {
	key := params.Cate
	if len(params.CNames) > 0 {
		key += ":" + username
	}
	key += ":" + strconv.FormatInt(params.CID, 10)
	if len(params.MIDs) > 0 {
		ids := make([]string, len(params.MIDs))
		for i, id := range params.MIDs {
			ids[i] = strconv.FormatInt(int64(id), 10)
		}
		key += ":ids=" + strings.Join(ids, ",")
	}
	if params.OffsetID > 0 {
		key += ":offset=" + strconv.FormatInt(int64(params.OffsetID), 10)
	}
	if params.Words != "" {
		key += ":query=" + strconv.Quote(params.Words)
	}
	// Filters affect search/history, while Telegram ignores them for ID lookups.
	if len(params.MIDs) == 0 && params.Filter != nil {
		if _, empty := params.Filter.(*telegram.InputMessagesFilterEmpty); !empty {
			key += fmt.Sprintf(":filter=%T:%#v", params.Filter, params.Filter)
		}
	}
	return key + ":limit=" + strconv.Itoa(params.Limit)
}
