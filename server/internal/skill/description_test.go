package skill

import (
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
