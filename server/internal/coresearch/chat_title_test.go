package coresearch

import "testing"

func TestParseChatTitle(t *testing.T) {
	for _, tc := range []struct{ in, title string }{
		{"Hi.\n\n```chat-title\nStreet heat\n```\n", "Street heat"},
		{"```chat-title\n\"Quoted\"\n```", "Quoted"},
		{"Hi.\n```chat-title\nTwo\nlines\n```", ""},
		{"Hi.\n```chat-title\nevil‮eman\n```", ""},
		{"Hi.\n```chat-title\n" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n```", ""},
		{"Hi.\n```chat-title\nTitle\n```\nmore", ""},
		{"Hi. ```chat-title\nInline\n```", ""},
	} {
		if title, ok := ParseChatTitle(tc.in); title != tc.title || ok != (tc.title != "") {
			t.Errorf("%q: got %q %v", tc.in, title, ok)
		}
	}
}
