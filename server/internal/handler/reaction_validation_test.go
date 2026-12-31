package handler

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestValidReaction(t *testing.T) {
	tests := []struct {
		name  string
		emoji string
		valid bool
	}{
		{"thumbs up", "👍", true},
		{"ok hand", "👌", true},
		{"heart with VS16", "❤\ufe0f", true},
		{"heart without VS16", "❤", true},
		{"check mark", "✅", true},
		{"party", "🎉", true},
		{"confused", "😕", true},
		{"rocket", "🚀", true},
		{"eyes", "👀", true},
		{"ZWJ family", "👩\u200d👩\u200d👧\u200d👦", true},
		{"skin tone", "👍🏽", true},
		{"ZWJ profession with skin tone", "👩🏽\u200d🔬", true},
		{"country flag", "🇩🇰", true},
		{"subdivision flag Scotland", "🏴\U000e0067\U000e0062\U000e0073\U000e0063\U000e0074\U000e007f", true},
		{"subdivision flag England", "🏴\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f", true},
		{"subdivision flag Wales", "🏴\U000e0067\U000e0062\U000e0077\U000e006c\U000e0073\U000e007f", true},
		{"keycap", "1\ufe0f\u20e3", true},
		{"keycap hash", "#\ufe0f\u20e3", true},
		{"rainbow flag", "🏳\ufe0f\u200d🌈", true},
		{"RLO", "\u202e", false},
		{"RLO with text", "\u202eabc", false},
		{"zero width space", "\u200b", false},
		{"BOM", "\ufeff", false},
		{"LRM", "\u200e", false},
		{"tag character", "\U000e0041", false},
		{"plain text", "lol", false},
		{"RLM", "\u200f", false},
		{"Arabic letter mark", "\u061c", false},
		{"LRE", "👍\u202a", false},
		{"RLE", "👍\u202b", false},
		{"PDF", "👍\u202c", false},
		{"LRO", "👍\u202d", false},
		{"LRI", "\u2066👍", false},
		{"RLI", "\u2067👍", false},
		{"FSI", "\u2068👍", false},
		{"PDI", "👍\u2069", false},
		{"emoji with RLO", "\u202e👍", false},
		{"emoji with zero width space", "👍\u200b", false},
		{"emoji with text", "👍lol", false},
		{"leading ZWJ", "\u200d👍", false},
		{"trailing ZWJ", "👍\u200d", false},
		{"lone VS16", "\ufe0f", false},
		{"duplicate VS16", "❤\ufe0f\ufe0f", false},
		{"lone skin tone", "🏽", false},
		{"lone regional indicator", "🇩", false},
		{"arbitrary emoji tags", "🏴\U000e0041\U000e007f", false},
		{"unterminated subdivision flag", "🏴\U000e0067\U000e0062", false},
		{"tags on non-flag", "👍\U000e0067\U000e007f", false},
		{"digit", "1", false},
		{"several emoji", "👍🎉", false},
		{"empty", "", false},
		{"control", "👍\n", false},
		{"space", "👍 ", false},
		{"invalid UTF-8", "\xff", false},
		{"too long", strings.Repeat("👍", 17), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := validReaction(http.MethodPut, tc.emoji); got != tc.valid {
				t.Errorf("validReaction(PUT, %q) = %v, want %v", tc.emoji, got, tc.valid)
			}
		})
	}
}

func TestReactionAllowlistMatchesPicker(t *testing.T) {
	data, err := os.ReadFile("../../../apps/dashboard/src/data/emoji-data.ts")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(string(data), "const data:EmojiRecord[]=", 2)
	if len(parts) != 2 {
		t.Fatal("emoji catalogue missing")
	}
	var records []struct {
		Emoji string  `json:"emoji"`
		Skins [][]any `json:"skins"`
	}
	if err := json.Unmarshal([]byte(strings.SplitN(parts[1], ";\nexport default", 2)[0]), &records); err != nil {
		t.Fatal(err)
	}
	check := func(glyph string) {
		if !validReaction(http.MethodPut, glyph) {
			t.Errorf("picker reaction rejected: %q", glyph)
		}
	}
	for _, record := range records {
		check(record.Emoji)
		for _, skin := range record.Skins {
			check(skin[1].(string))
		}
	}
	for _, file := range []string{
		"../../../apps/dashboard/src/features/runs/RunReactions.vue",
		"../../../apps/dashboard/src/features/studies/StudyDescriptionControls.vue",
	} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`const quick = \[([^\]]*)\]`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("quick reactions missing in %s", file)
		}
		values := regexp.MustCompile(`'([^']+)'`).FindAllSubmatch(m[1], -1)
		if len(values) == 0 {
			t.Fatalf("quick reactions empty in %s", file)
		}
		for _, v := range values {
			check(string(v[1]))
		}
	}
}
