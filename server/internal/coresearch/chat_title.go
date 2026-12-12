package coresearch

import (
	"strings"
	"unicode"
)

const chatTitleFence = "```chat-title\n"

// MaxChatTitle matches the limit the first-turn prompt gives the agent.
const MaxChatTitle = 60

// ParseChatTitle reads the trailing chat-title block of an agent's raw reply.
// The fence rule matches coresearch_settle, which removes the block from the
// stored reply whether or not the title inside is usable.
func ParseChatTitle(text string) (string, bool) {
	trimmed := strings.TrimRight(text, " \t\r\n\f\v")
	start := strings.LastIndex(trimmed, chatTitleFence)
	if start < 0 || (start > 0 && trimmed[start-1] != '\n') {
		return "", false
	}
	raw, ended := strings.CutSuffix(trimmed[start+len(chatTitleFence)-1:], "\n```")
	if !ended || strings.Contains(raw, "`") {
		return "", false
	}
	title := strings.Trim(strings.TrimSpace(raw), "\"'#* ")
	if title == "" || len([]rune(title)) > MaxChatTitle {
		return "", false
	}
	for _, r := range title {
		// Control and format characters (newlines, bidi overrides, zero-width).
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", false
		}
	}
	return title, true
}

// FirstTurnTitle is the provisional title a conversation gets from its first message.
func FirstTurnTitle(body string) string {
	r := []rune(strings.TrimSpace(body))
	return string(r[:min(80, len(r))])
}
