package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/service"
	"lykeion/server/pkg/agent"
	db "lykeion/server/pkg/db/generated"
)

func TestCoresearchAgentTitlesConversation(t *testing.T) {
	const first = "Hello from Android. Reply with one short sentence."
	for _, tc := range []struct {
		name, title, want string
		renamed            bool
	}{
		{"agent title", "Android connection check", "Android connection check", false},
		{"researcher rename kept", "Android connection check", "Mine", true},
		{"rejected title still hidden", "Two\nlines", first, false},
	} {
		renamed := tc.renamed
		t.Run(tc.name, func(t *testing.T) {
			s, owner, _, _, ws, _ := csFixture(t)
			ref := csRegister(t, s, owner, ws, "titles", "claude")
			var accepted struct {
				Conversation db.CoresearchConversation
				Run          db.AgentRun
			}
			if code := s.call(t, "POST", "/api/coresearch/conversations", owner, ws, map[string]string{"body": first, "request_id": uuid.NewString()}, &accepted); code != 201 {
				t.Fatalf("accept %d", code)
			}
			if !strings.Contains(accepted.Run.Prompt, "chat-title") {
				t.Fatal("first turn does not ask for a title")
			}
			path := "/api/coresearch/conversations/" + accepted.Conversation.ID.String()
			if renamed {
				if code := s.call(t, "PATCH", path, owner, ws, map[string]any{"title": "Mine"}, nil); code != 200 {
					t.Fatalf("rename %d", code)
				}
			}
			got := csClaim(t, s, owner, ref)
			if len(got) != 1 {
				t.Fatal(got)
			}
			ref.Attempt = got[0].AgentRun.Attempt
			id := uuid.MustParse(s.userID(t, owner))
			run := accepted.Run.ID
			if e := s.H.AgentRuns.Start(t.Context(), id, ref, run); e != nil {
				t.Fatal(e)
			}
			reply, _ := json.Marshal("Hello, your message came through.\n\n```chat-title\n" + tc.title + "\n```\n")
			if e := s.H.AgentRuns.Messages(t.Context(), id, ref, run, []service.Message{{Seq: 1, Type: "text", Content: reply}}); e != nil {
				t.Fatal(e)
			}
			if _, e := s.H.AgentRuns.Complete(t.Context(), id, ref, run, service.Report{Usage: []agent.Usage{}}); e != nil {
				t.Fatal(e)
			}
			var messages []db.ListCoresearchMessagesRow
			if code := s.call(t, "GET", "/api/mobile/coresearch/"+accepted.Conversation.ID.String()+"/messages", owner, ws, nil, &messages); code != 200 || len(messages) != 2 || messages[1].Body != "Hello, your message came through." {
				t.Fatalf("%d %+v", code, messages)
			}
			want := tc.want
			var conversations []db.ListCoresearchConversationsRow
			if code := s.call(t, "GET", "/api/coresearch/conversations", owner, ws, nil, &conversations); code != 200 || len(conversations) != 1 || conversations[0].Title != want {
				t.Fatalf("%d %+v", code, conversations)
			}
			var next struct{ Run db.AgentRun }
			if code := s.call(t, "POST", path+"/turns", owner, ws, map[string]string{"body": "And again", "request_id": uuid.NewString()}, &next); code != 201 || strings.Contains(next.Run.Prompt, "chat-title") {
				t.Fatalf("second turn %d asks for a title", code)
			}
		})
	}
}
