package handler

import (
	"fmt"
	"testing"

	"lykeion/server/internal/store"
)

func TestReactionEndpointsRefuseNonEmoji(t *testing.T) {
	l, run := groundingLab(t)
	l.s.H.Engine = nil
	endpoints := []struct {
		name, path, table string
	}{
		{"study", "/api/cards/" + l.card.ID + "/reactions", "study_reaction"},
		{"run", "/api/cards/" + l.card.ID + "/runs/" + run.id + "/reactions", "run_reaction"},
	}
	invalid := []string{
		"\u202e", "\u202eabc", "\u200b", "\ufeff", "\u200e", "\U000E0041", "lol", "\u202e👍",
	}
	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			rows := func() int {
				return l.s.count(t, "SELECT count(*) FROM "+ep.table+" WHERE workspace_id=$1", l.ws)
			}
			events := func() int {
				return l.s.count(t, "SELECT count(*) FROM event WHERE workspace_id=$1 AND type IN ('study.reactions_changed','study.run_reactions_changed')", l.ws)
			}
			beforeRows, beforeEvents := rows(), events()
			for _, emoji := range invalid {
				t.Run(fmt.Sprintf("%q", emoji), func(t *testing.T) {
					// A successful response is an array; decode generically so the
					// assertions also run when the endpoint wrongly accepts the value.
					var raw any
					code := l.s.call(t, "PUT", ep.path, l.jwt, l.ws, map[string]string{"emoji": emoji}, &raw)
					message := ""
					if m, ok := raw.(map[string]any); ok {
						message, _ = m["error"].(string)
					}
					if code != 400 || message != "invalid reaction" {
						t.Errorf("PUT %q: %d %+v, want 400 invalid reaction", emoji, code, raw)
					}
					if got := rows(); got != beforeRows {
						t.Errorf("PUT %q: %d reaction rows, want %d", emoji, got, beforeRows)
					}
					if got := events(); got != beforeEvents {
						t.Errorf("PUT %q: %d reaction events, want %d", emoji, got, beforeEvents)
					}
				})
			}
			for _, emoji := range []string{"👍", "❤\ufe0f", "🎉", "👩\u200d👩\u200d👧\u200d👦", "👍🏽", "🇩🇰", "🏴\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"} {
				if code := l.s.call(t, "PUT", ep.path, l.jwt, l.ws, map[string]string{"emoji": emoji}, nil); code != 200 {
					t.Errorf("PUT valid %q: %d", emoji, code)
				}
				if code := l.s.call(t, "DELETE", ep.path, l.jwt, l.ws, map[string]string{"emoji": emoji}, nil); code != 200 {
					t.Errorf("DELETE valid %q: %d", emoji, code)
				}
			}
		})
	}
}

func TestLegacyReactionsRemainReadableAndRemovable(t *testing.T) {
	l, run := groundingLab(t)
	l.s.H.Engine = nil
	var user string
	if err := l.s.Env.Owner.QueryRow(t.Context(), "SELECT owner_id FROM card WHERE id=$1", l.card.ID).Scan(&user); err != nil {
		t.Fatal(err)
	}
	for _, ep := range []struct{ path, insert, target string }{
		{"/api/cards/" + l.card.ID + "/reactions", "INSERT INTO study_reaction(workspace_id,card_id,user_id,emoji) VALUES($1,$2,$3,$4)", l.card.ID},
		{"/api/cards/" + l.card.ID + "/runs/" + run.id + "/reactions", "INSERT INTO run_reaction(workspace_id,run_id,user_id,emoji) VALUES($1,$2,$3,$4)", run.id},
	} {
		legacy := "\u202e"
		if _, err := l.s.Env.Owner.Exec(t.Context(), ep.insert, l.ws, ep.target, user, legacy); err != nil {
			t.Fatal(err)
		}
		var got []store.StudyReaction
		if code := l.s.call(t, "GET", ep.path, l.jwt, l.ws, nil, &got); code != 200 || len(got) != 1 || got[0].Emoji != legacy || !got[0].Mine {
			t.Fatalf("legacy read: %d %+v", code, got)
		}
		if code := l.s.call(t, "PUT", ep.path, l.jwt, l.ws, map[string]string{"emoji": legacy}, nil); code != 400 {
			t.Errorf("legacy re-add: %d, want 400", code)
		}
		got = nil
		if code := l.s.call(t, "DELETE", ep.path, l.jwt, l.ws, map[string]string{"emoji": legacy}, &got); code != 200 || len(got) != 0 {
			t.Errorf("legacy delete: %d %+v", code, got)
		}
	}
}
