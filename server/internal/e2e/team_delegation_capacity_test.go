package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lykeion/server/internal/apiclient"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/store"
	"lykeion/server/internal/testutil"
	db "lykeion/server/pkg/db/generated"
)

func TestTeamDelegationCapacity(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		slots, studies, maxLeaders int
	}{{"slots_2", 2, 1, 1}, {"slots_1", 1, 1, 2}, {"saturated_slots_2", 2, 2, 4}} {
		slots := tc.slots
		t.Run(tc.name, func(t *testing.T) {
			l := newBoardLab(t)
			// Put the fake CLI's MCP client in the same test-only PATH as lyk.
			exe, err := os.Executable()
			must(t, err)
			bin, err := os.ReadFile(exe)
			must(t, err)
			binDir := filepath.SplitList(os.Getenv("PATH"))[0]
			must(t, os.WriteFile(filepath.Join(binDir, "team-capacity-helper"), bin, 0700))
			hold := filepath.Join(binDir, "team-capacity-hold")
			if tc.studies > 1 {
				must(t, os.WriteFile(hold, nil, 0600))
			}

			ctx := t.Context()
			archive := testutil.Pack(t, testutil.PackOpts{Name: "capacity", Stage: "grounding"})
			p, err := pack.Parse(archive)
			must(t, err)
			key, err := pack.PutBlob(ctx, l.h.Blobs, l.ws, archive, p.SHA256)
			must(t, err)
			var team db.FieldPack
			must(t, l.st.InWorkspace(ctx, l.ws, l.owner, func(tx *store.Tx) error {
				team, err = pack.Insert(ctx, tx, key, p, &l.owner)
				return err
			}))
			jwt, err := l.h.JWT.Issue(l.owner, "a@lab.org")
			must(t, err)
			api := &apiclient.Client{Server: l.url, Token: jwt, Workspace: l.ws.String()}
			must(t, api.Do(ctx, "POST", "/api/teams/"+team.ID.String()+"/add", nil, nil))
			for i := range tc.studies {
				must(t, api.Do(ctx, "POST", "/api/cards", map[string]any{
					"question": fmt.Sprintf("What evidence is available for question %d?", i+1),
					"assignee": map[string]any{"type": "team", "teams": map[string]uuid.UUID{"grounding": team.ID}},
				}, nil))
			}
			defer l.runWithSlots(t, "claude", "testdata/fake-team-delegation.sh", slots)()
			if tc.studies > 1 {
				waitFor(t, "both leaders occupying the daemon before delegation", func() bool {
					var running, members int
					must(t, l.env.Owner.QueryRow(ctx, `
						SELECT count(*) FILTER (WHERE role='leader' AND status='running'),
						       count(*) FILTER (WHERE role='member-1')
						FROM agent_run WHERE workspace_id=$1
					`, l.ws).Scan(&running, &members))
					if members != 0 {
						t.Fatal("delegation escaped the fixture barrier")
					}
					return running == slots
				})
				must(t, os.Remove(hold))
			}

			var completedLeaders, completedMembers, active, leaders, members int
			for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
				must(t, l.env.Owner.QueryRow(ctx, `
					SELECT count(DISTINCT card_id) FILTER (WHERE role='leader' AND status='completed'),
					       count(DISTINCT card_id) FILTER (WHERE role='member-1' AND status='completed'),
					       count(*) FILTER (WHERE status IN ('dispatched', 'running')),
					       count(*) FILTER (WHERE role='leader'),
					       count(*) FILTER (WHERE role='member-1')
					FROM agent_run WHERE workspace_id=$1
				`, l.ws).Scan(&completedLeaders, &completedMembers, &active, &leaders, &members))
				if active > slots {
					t.Fatalf("%d active runs exceed %d daemon slots", active, slots)
				}
				if completedLeaders == tc.studies && completedMembers == tc.studies {
					minLeaders := tc.studies
					if tc.studies >= slots {
						minLeaders++ // At least one leader must have yielded to free the first slot.
					}
					if leaders < minLeaders || leaders > tc.maxLeaders || members != tc.studies {
						t.Fatalf("with %d slots got %d leaders and %d members", slots, leaders, members)
					}
					t.Logf("%d leaders received member results and completed with %d daemon slots", tc.studies, slots)
					return
				}
			}
			t.Fatalf("delegation stalled with %d slots (%d leaders and %d members completed)", slots, completedLeaders, completedMembers)
		})
	}
}

// TestTeamCapacityMCPHelper is the fake Claude CLI's client for the real local door.
func TestTeamCapacityMCPHelper(t *testing.T) {
	path := os.Getenv("LYK_CAPACITY_MCP_CONFIG")
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	var config struct {
		Servers map[string]struct {
			URL     string
			Headers map[string]string
		} `json:"mcpServers"`
	}
	must(t, json.Unmarshal(raw, &config))
	door := config.Servers["lyk_door"]
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "capacity-fixture", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: door.URL, HTTPClient: &http.Client{
			Transport: boardSourceBearer(strings.TrimPrefix(door.Headers["Authorization"], "Bearer ")),
		}}, nil)
	must(t, err)
	defer client.Close()

	call := func(name string, args map[string]any, out any) {
		t.Helper()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		must(t, err)
		if result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s failed: %+v", name, result)
		}
		content, ok := result.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("%s returned %T, want text", name, result.Content[0])
		}
		must(t, json.Unmarshal([]byte(content.Text), out))
	}
	ticket := os.Getenv("LYK_CAPACITY_TICKET")
	if ticket == "" {
		exe, err := os.Executable()
		must(t, err)
		hold := filepath.Join(filepath.Dir(exe), "team-capacity-hold")
		waitFor(t, "test harness to release delegation", func() bool {
			_, err := os.Stat(hold)
			if os.IsNotExist(err) {
				return true
			}
			must(t, err)
			return false
		})
		var assignment struct{ Ticket string }
		call("ask_member", map[string]any{"member": "member-1", "task": "Check for relevant evidence."}, &assignment)
		ticket = assignment.Ticket
	}
	var result struct {
		Status string
		HandIn struct {
			ID string `json:"agent_run_id"`
		} `json:"hand_in"`
	}
	call("member_result", map[string]any{"ticket": ticket}, &result)
	if result.Status != "done" || result.HandIn.ID != ticket {
		t.Fatalf("member_result returned no completed hand-in: %+v", result)
	}
}
