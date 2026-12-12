package main

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/xAmarnath/gogram/telegram"
)

// A 4000-byte cap is conservative for encoded HTML and raw UTF-8 alike:
// the visible UTF-16 text stays below Telegram's 4096-character limit.
const maxReplyHTMLBytes = 4000

// diagnosticReplyPages repeats a short caller-supplied heading so every page
// remains meaningful even when a fragment contains only whitespace. Send these
// pages without entity parsing to preserve whitespace at page boundaries.
func diagnosticReplyPages(prefix, detail string) []string {
	var pages []string
	var page strings.Builder
	page.WriteString(prefix)
	for _, r := range detail {
		text := string(r)
		if page.Len()+len(text) > maxReplyHTMLBytes {
			pages = append(pages, page.String())
			page.Reset()
			page.WriteString(prefix)
		}
		page.WriteString(text)
	}
	return append(pages, page.String())
}

type logReplyPage struct {
	text     string
	entities []telegram.MessageEntity
}

func logReplyPages(lines []string) []logReplyPage {
	if len(lines) == 0 {
		return nil
	}
	heading := fmt.Sprintf("📜 系统日志 (最后 %d 行)", len(lines))
	headingLength := int32(len(utf16.Encode([]rune(heading))))
	bodyOffset := headingLength + 2 // The heading is followed by two newlines.
	var pages []logReplyPage
	for _, text := range diagnosticReplyPages(heading+"\n\n", strings.Join(lines, "\n")+"\n") {
		pages = append(pages, logReplyPage{
			text: text,
			entities: []telegram.MessageEntity{
				&telegram.MessageEntityBold{Offset: 0, Length: headingLength},
				&telegram.MessageEntityPre{Offset: bodyOffset, Length: int32(len(utf16.Encode([]rune(text)))) - bodyOffset},
			},
		})
	}
	return pages
}

func directDownloadLink(link string) (string, error) {
	parsed, err := url.Parse(link)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set("download", "true")
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func linkReplyPages(links []string) ([]string, error) {
	if len(links) == 0 {
		return nil, nil
	}
	heading := fmt.Sprintf("<b>🔗 成功提取 %d 个链接</b>\n\n", len(links))
	var pages []string
	var page strings.Builder
	page.WriteString(heading)
	for i, link := range links {
		download, err := directDownloadLink(link)
		if err != nil {
			return nil, err
		}
		escaped := html.EscapeString(link)
		entry := fmt.Sprintf("<b>%d.</b> <code>%s</code>\n👉 <a href=\"%s\">点击直接下载</a>\n\n", i+1, escaped, html.EscapeString(download))
		if len(heading)+len(entry) > maxReplyHTMLBytes {
			// Preserve one copyable URL when repeating it in a clickable anchor
			// would be too large. Never split a URL or an HTML entity.
			entry = fmt.Sprintf("<b>%d.</b> <code>%s</code>\n\n", i+1, escaped)
			if len(heading)+len(entry) > maxReplyHTMLBytes {
				return nil, errors.New("单个链接过长，无法放入 Telegram 消息")
			}
		}
		if page.Len()+len(entry) > maxReplyHTMLBytes {
			pages = append(pages, page.String())
			page.Reset()
			page.WriteString(heading)
		}
		page.WriteString(entry)
	}
	pages = append(pages, page.String())
	return pages, nil
}

type listReplyEntry struct {
	value string
	code  bool
}

func listReplyPages(heading string, entries []listReplyEntry) ([]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	const separator = "━━━━━━━━━━━━━━━\n"
	pagePrefix := heading + separator
	if len(pagePrefix) > maxReplyHTMLBytes {
		return nil, errors.New("列表标题过长，无法放入 Telegram 消息")
	}
	var pages []string
	var page strings.Builder
	page.WriteString(pagePrefix)
	hasRows := false
	flush := func() {
		pages = append(pages, page.String())
		page.Reset()
		page.WriteString(pagePrefix)
		hasRows = false
	}

	for index, entry := range entries {
		var escaped strings.Builder
		for _, r := range entry.value {
			escaped.WriteString(html.EscapeString(string(r)))
		}
		value := escaped.String()
		open, close := "", ""
		if entry.code {
			open, close = "<code>", "</code>"
		}
		row := fmt.Sprintf("#%d. %s%s%s\n", index, open, value, close)
		if page.Len()+len(row) > maxReplyHTMLBytes && hasRows {
			flush()
		}
		if page.Len()+len(row) <= maxReplyHTMLBytes {
			page.WriteString(row)
			hasRows = true
			continue
		}

		tokens := make([]string, 0, len(entry.value))
		for _, r := range entry.value {
			tokens = append(tokens, html.EscapeString(string(r)))
		}
		for offset, continued := 0, false; offset < len(tokens); continued = true {
			label := fmt.Sprintf("#%d. ", index)
			if continued {
				label = fmt.Sprintf("#%d. (续) ", index)
			}
			prefix := label + open
			suffix := close + "\n"
			if len(pagePrefix)+len(prefix)+len(suffix)+len(tokens[offset]) > maxReplyHTMLBytes {
				return nil, errors.New("列表条目单个字符超过消息长度限制")
			}
			available := maxReplyHTMLBytes - page.Len() - len(prefix) - len(suffix)
			if available < len(tokens[offset]) && hasRows {
				flush()
				available = maxReplyHTMLBytes - page.Len() - len(prefix) - len(suffix)
			}
			if available < len(tokens[offset]) {
				return nil, errors.New("列表标题过长，无法放入 Telegram 消息")
			}
			var chunk strings.Builder
			for offset < len(tokens) && chunk.Len()+len(tokens[offset]) <= available {
				chunk.WriteString(tokens[offset])
				offset++
			}
			page.WriteString(prefix)
			page.WriteString(chunk.String())
			page.WriteString(suffix)
			hasRows = true
			if offset < len(tokens) {
				flush()
			}
		}
	}
	if hasRows {
		pages = append(pages, page.String())
	}
	return pages, nil
}
