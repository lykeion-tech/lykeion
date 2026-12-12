package coresearch

import "strings"

const chatTitleFence = "```chat-title\n"

// ParseChatTitle splits a trailing chat-title block from a settled reply.
func ParseChatTitle(text string) (title, rest string, ok bool) {
	trimmed := strings.TrimRight(text, " \t\r\n")
	start := strings.LastIndex(trimmed, chatTitleFence)
	if start < 0 || (start > 0 && trimmed[start-1] != '\n') {
		return "", text, false
	}
	raw, ended := strings.CutSuffix(trimmed[start+len(chatTitleFence):], "\n```")
	title = strings.Trim(strings.TrimSpace(raw), "\"'#* ")
	if !ended || title == "" || strings.ContainsAny(title, "\n\x00") || len([]rune(title)) > 80 {
		return "", text, false
	}
	return title, strings.TrimSpace(trimmed[:start]), true
}

// FirstTurnTitle is the provisional title a conversation gets from its first message.
func FirstTurnTitle(body string) string {
	r := []rune(strings.TrimSpace(body))
	return string(r[:min(80, len(r))])
}
