package handler

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

// validReaction accepts one complete emoji from the same catalogue the dashboard
// picker uses, including skin tones, ZWJ sequences, keycaps and flags.
func validReaction(method, emoji string) bool {
	if emoji == "" || len(emoji) > 64 || !utf8.ValidString(emoji) ||
		strings.IndexFunc(emoji, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) >= 0 {
		return false
	}
	// Owners can still remove reactions saved before the emoji allowlist.
	if method == http.MethodDelete {
		return true
	}
	return validEmojiAvatar("emoji:" + emoji)
}
