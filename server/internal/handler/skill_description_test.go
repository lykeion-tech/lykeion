package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"lykeion/server/internal/skill"
)

func skillDescriptionContent(name, description string) string {
	// JSON strings are valid YAML double-quoted scalars.
	d, _ := json.Marshal(description)
	return "---\nname: " + name + "\ndescription: " + string(d) + "\n---\nDo the research.\n"
}

func TestSkillDescriptionValidationOnCreateAndUpdate(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	member := s.member(t, owner, ws.ID, "member@lab.org", "member")

	exact := strings.Repeat("😀", 1024)
	var got skillView
	if c := s.call(t, "POST", "/api/skills", member, ws.ID, map[string]string{"name": "description-method", "description": exact}, &got); c != 201 || got.Description != exact {
		t.Fatalf("create with 1024 characters: %d, description length %d bytes", c, len(got.Description))
	}

	type invalidCase struct {
		description string
		message     string
	}
	cases := []invalidCase{
		{strings.Repeat("a", 1025), "at most 1024 characters"},
		{strings.Repeat("😀", 1025), "at most 1024 characters"},
		{strings.Repeat("AUV skill. ", 2000), "at most 1024 characters"},
	}
	for _, r := range []rune{0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2060, 0x2061, 0x2062, 0x2063, 0x2064, 0x2066, 0x2067, 0x2068, 0x2069, 0xfeff, 0xe0000, 0xe0001, 0xe0041, 0xe007f} {
		cases = append(cases, invalidCase{"AUV " + string(r) + "skill", fmt.Sprintf("U+%04X", r)})
	}
	for i, tc := range cases {
		name := fmt.Sprintf("invalid-description-%d", i)
		var failure struct{ Error string }
		if c := s.call(t, "POST", "/api/skills", member, ws.ID, map[string]string{"name": name, "description": tc.description}, &failure); c != 400 || !strings.Contains(failure.Error, tc.message) {
			t.Errorf("create case %d: status %d, error %q, want %q", i, c, failure.Error, tc.message)
		}
		failure.Error = ""
		body := map[string]any{"revision": got.Revision, "content": skillDescriptionContent(got.Name, tc.description)}
		if c := s.call(t, "PATCH", "/api/skills/"+got.ID, member, ws.ID, body, &failure); c != 400 || !strings.Contains(failure.Error, tc.message) {
			t.Errorf("update case %d: status %d, error %q, want %q", i, c, failure.Error, tc.message)
		}
	}
	if n := s.count(t, `SELECT count(*) FROM workspace_skill WHERE workspace_id=$1`, ws.ID); n != 1 {
		t.Fatalf("rejected creates persisted: %d skills", n)
	}
	var saved skillView
	if c := s.call(t, "GET", "/api/skills/"+got.ID, member, ws.ID, nil, &saved); c != 200 || saved.Revision != 1 || saved.Description != exact {
		t.Fatalf("rejected updates changed skill: status %d, revision %d", c, saved.Revision)
	}

	for _, description := range []string{strings.Repeat("b", 1024), strings.Repeat("é", 1024), "تحليل بيانات AUV\nАнализ данных\t日本語", ""} {
		body := map[string]any{"revision": got.Revision, "content": skillDescriptionContent(got.Name, description)}
		if c := s.call(t, "PATCH", "/api/skills/"+got.ID, member, ws.ID, body, &got); c != 200 || got.Description != description {
			t.Fatalf("valid update: status %d, wanted %d bytes, got %d", c, len(description), len(got.Description))
		}
	}

	service := skill.Service{Store: s.H.Store, Blobs: s.H.Blobs}
	var user uuid.UUID
	if err := s.Env.Owner.QueryRow(context.Background(), `SELECT id FROM "user" WHERE email='member@lab.org'`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	for _, description := range []string{strings.Repeat("a", 1025), "hidden\u202etext"} {
		_, err := skill.ImportFolder(context.Background(), &service, uuid.MustParse(ws.ID), user, map[string][]byte{
			"SKILL.md": []byte(skillDescriptionContent("imported-description", description)),
		})
		if err == nil {
			t.Fatal("import accepted an invalid description")
		}
	}
}

func TestLegacySkillDescriptionsRemainReadable(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	ctx := context.Background()

	for i, description := range []string{strings.Repeat("legacy ", 300), "legacy \u202edescription"} {
		name := fmt.Sprintf("legacy-description-%d", i)
		original := createSkillFixture(t, s, owner, ws.ID, name)
		content := skillDescriptionContent(name, description)
		data, err := skill.Tar(skill.Bundle{Name: name, Files: map[string][]byte{"SKILL.md": []byte(content)}})
		if err != nil {
			t.Fatal(err)
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(data))
		key := ws.ID + "/skills/" + sum
		if err := s.H.Blobs.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		manifest, _ := json.Marshal(map[string]any{
			"Files": []skill.FileMeta{{Path: "SKILL.md", Size: int64(len(content)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}},
		})
		tx, err := s.Env.Owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO workspace_skill_version (workspace_id,skill_id,revision,name,description,sha256,manifest,blob_key) VALUES ($1,$2,2,$3,$4,$5,$6,$7)`, ws.ID, original.ID, name, description, sum, manifest, key); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `UPDATE workspace_skill SET revision=2 WHERE workspace_id=$1 AND id=$2`, ws.ID, original.ID); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}

		var saved skillView
		if c := s.call(t, "GET", "/api/skills/"+original.ID, owner, ws.ID, nil, &saved); c != 200 || saved.Description != description || saved.Content != content {
			t.Fatalf("legacy read: status %d, revision %d", c, saved.Revision)
		}
		var list []skillView
		if c := s.call(t, "GET", "/api/skills", owner, ws.ID, nil, &list); c != 200 {
			t.Fatalf("legacy list: %d", c)
		}
		found := false
		for _, item := range list {
			if item.ID == original.ID && item.Description == description {
				found = true
			}
		}
		if !found {
			t.Fatal("legacy skill missing from list")
		}
		if c := s.call(t, "PATCH", "/api/skills/"+original.ID, owner, ws.ID, map[string]any{"revision": 2, "content": content}, nil); c != 400 {
			t.Fatalf("saving legacy description again: %d", c)
		}
		if i == 0 {
			fixed := skillDescriptionContent(name, "Fixed description")
			if c := s.call(t, "PATCH", "/api/skills/"+original.ID, owner, ws.ID, map[string]any{"revision": 2, "content": fixed}, &saved); c != 200 || saved.Description != "Fixed description" {
				t.Fatalf("correcting legacy skill: %d", c)
			}
		} else {
			if c := s.call(t, "DELETE", "/api/skills/"+original.ID, owner, ws.ID, map[string]any{"revision": 2}, nil); c != 204 {
				t.Fatalf("deleting legacy skill: %d", c)
			}
		}
	}
}

func TestSkillDescriptionAllowsJoiners(t *testing.T) {
	s := newServer(t)
	owner := s.signIn(t, "owner@lab.org")
	ws := s.workspace(t, owner, "lab")
	persian := "تحلیل داده\u200cهای زیرآبی"
	emoji := "Research 🔬 with a scientist 👩\u200d🔬"
	var got skillView
	if c := s.call(t, "POST", "/api/skills", owner, ws.ID, map[string]string{"name": "joined-description", "description": persian}, &got); c != 201 || got.Description != persian {
		t.Fatalf("create with ZWNJ: %d, %q", c, got.Description)
	}
	for _, description := range []string{emoji, persian} {
		body := map[string]any{"revision": got.Revision, "content": skillDescriptionContent(got.Name, description)}
		if c := s.call(t, "PATCH", "/api/skills/"+got.ID, owner, ws.ID, body, &got); c != 200 || got.Description != description {
			t.Fatalf("update %q: %d, %q", description, c, got.Description)
		}
	}
}
