package skill

import (
	"fmt"
	"strings"
	"testing"

	"lykeion/server/internal/science"
)

func TestBundledSkillDescriptionsRemainValid(t *testing.T) {
	skills := science.Skills()
	if len(skills) == 0 {
		t.Fatal("no bundled skills")
	}
	for _, sk := range skills {
		b, err := bundled(sk.Name)
		if err != nil {
			t.Errorf("%s: %v", sk.Name, err)
			continue
		}
		b.Name = sk.Name
		b.Description = sk.Description
		if err := validateDescription(sk.Description); err != nil {
			t.Errorf("%s: %v", sk.Name, err)
		}
		if err := Validate(b); err != nil {
			t.Errorf("%s: %v", sk.Name, err)
		}
		if _, err := writeMetadata(b); err != nil {
			t.Errorf("%s metadata: %v", sk.Name, err)
		}
	}
}

func TestDescriptionUnicodeCharacters(t *testing.T) {
	for _, description := range []string{
		"تحلیل داده\u200cهای زیرآبی",
		"👩\u200d🔬",
		"تحليل بيانات AUV",
	} {
		if err := validateDescription(description); err != nil {
			t.Errorf("%q: %v", description, err)
		}
	}
	blocked := []rune{0x061c, 0x200e, 0x200f, 0xfeff}
	for _, span := range [][2]rune{{0x202a, 0x202e}, {0x2060, 0x2064}, {0x2066, 0x2069}, {0xe0000, 0xe007f}} {
		for r := span[0]; r <= span[1]; r++ {
			blocked = append(blocked, r)
		}
	}
	for _, r := range blocked {
		err := validateDescription("AUV " + string(r) + "skill")
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("U+%04X", r)) {
			t.Errorf("U+%04X: %v, want rejection", r, err)
		}
	}
	if err := validateDescription("hidden\u202etext"); err == nil {
		t.Error("U+202E was accepted")
	}
}
