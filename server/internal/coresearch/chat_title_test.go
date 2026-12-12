package coresearch

import "testing"

func TestParseChatTitle(t *testing.T) {
	for _, tc := range []struct{ in, title, rest string }{
		{"Hi.\n\n```chat-title\nStreet heat\n```\n", "Street heat", "Hi."},
		{"```chat-title\n\"Quoted\"\n```", "Quoted", ""},
		{"Hi.\n```chat-title\nTwo\nlines\n```", "", ""},
		{"Hi.\n```chat-title\nTitle\n```\nmore", "", ""},
		{"Hi. ```chat-title\nInline\n```", "", ""},
	} {
		title, rest, ok := ParseChatTitle(tc.in)
		if title != tc.title || ok != (tc.title != "") || (ok && rest != tc.rest) || (!ok && rest != tc.in) {
			t.Errorf("%q: got %q %q %v", tc.in, title, rest, ok)
		}
	}
}
