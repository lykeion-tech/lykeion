package migrations_test

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/testutil"
	"lykeion/server/migrations"
	"lykeion/server/pkg/agent"
)

func TestMigration0101AllowsProviders(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	file := func(name string) string {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	exec := func(q string, args ...any) error {
		_, err := env.Owner.Exec(ctx, q, args...)
		return err
	}
	// Down and up again on rows that use only the old values.
	if err := exec(file("0101_providers.down.sql")); err != nil {
		t.Fatalf("down on old values: %v", err)
	}
	if err := exec(file("0101_providers.up.sql")); err != nil {
		t.Fatalf("up: %v", err)
	}
	u, ws, card := seedWorkspace(t, env)
	if err := exec(`INSERT INTO agent_run (workspace_id,responsible_user_id,harness,card_id,board_column,round,role,prompt) VALUES ($1,$2,'kimi',$3,'grounding',1,'scoper','p')`, ws, u, card); err != nil {
		t.Fatalf("kimi agent_run: %v", err)
	}
	if err := exec(`INSERT INTO runtime (workspace_id,owner_id,daemon_id,harness) VALUES ($1,$2,'d','kimi')`, ws, u); err != nil {
		t.Fatalf("kimi runtime: %v", err)
	}
	if err := exec(`UPDATE card SET auditor_cli='kimi' WHERE id=$1`, card); err == nil || !strings.Contains(err.Error(), "card_auditor_cli_check") {
		t.Fatalf("auditor_cli kimi: %v", err)
	}
	if err := exec(`UPDATE card SET study_cli='kimi' WHERE id=$1`, card); err == nil || !strings.Contains(err.Error(), "card_study_cli_check") {
		t.Fatalf("study_cli kimi: %v", err)
	}
	if err := exec(file("0101_providers.down.sql")); err == nil {
		t.Fatal("down succeeded while a kimi row exists")
	}
}

func TestMigration0120AllowsGrok(t *testing.T) {
	env := testutil.Setup(t)
	ctx := t.Context()
	migrate := func(direction string) error {
		b, err := fs.ReadFile(migrations.FS, "0120_grok."+direction+".sql")
		if err != nil {
			t.Fatal(err)
		}
		_, err = env.Owner.Exec(ctx, string(b))
		return err
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := env.Owner.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	u, ws, card := seedWorkspace(t, env)
	agentID, project, chat := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO member (workspace_id,user_id,role) VALUES ($1,$2,'owner')`, ws, u)
	exec(`INSERT INTO runtime (workspace_id,owner_id,daemon_id,harness) VALUES ($1,$2,'d','claude'),($1,$2,'d','hermes'),($1,$2,'d','cursor')`, ws, u)
	exec(`INSERT INTO agent (id,workspace_id,owner_id,name,harness) VALUES ($1,$2,$3,'a','claude')`, agentID, ws, u)
	exec(`INSERT INTO agent_run (workspace_id,responsible_user_id,harness,card_id,board_column,round,role,prompt) VALUES ($1,$2,'claude',$3,'grounding',1,'scoper','p')`, ws, u, card)
	exec(`INSERT INTO coresearch_project (id,workspace_id,name,created_by) VALUES ($1,$2,'p',$3)`, project, ws, u)
	exec(`INSERT INTO coresearch_chat (id,workspace_id,project_id,owner_id,mode,cli) VALUES ($1,$2,$3,$4,'experiment','claude')`, chat, ws, project, u)
	exec(`INSERT INTO coresearch_conversation (workspace_id,owner_id,agent_id,project_id,chat_id,snapshot_harness,snapshot_model,snapshot_instructions) VALUES ($1,$2,$3,$4,$5,'claude','','')`, ws, u, agentID, project, chat)
	downAndUp := func() {
		t.Helper()
		for _, direction := range []string{"down", "up"} {
			if err := migrate(direction); err != nil {
				t.Fatalf("%s: %v", direction, err)
			}
		}
	}
	downAndUp()
	for _, c := range [][2]string{
		{"runtime", "harness"}, {"agent", "harness"}, {"agent_run", "harness"},
		{"coresearch_chat", "cli"}, {"coresearch_conversation", "snapshot_harness"},
	} {
		table, column := c[0], c[1]
		exec(`UPDATE ` + table + ` SET ` + column + `='grok' WHERE ` + column + `='claude'`)
		// One grok row in any of the tables stops the rollback.
		if err := migrate("down"); err == nil || !strings.Contains(err.Error(), table+"_"+column+"_check") {
			t.Fatalf("down with a grok row in %s: %v", table, err)
		}
		if err := migrate("up"); err != nil {
			t.Fatalf("up with a grok row in %s: %v", table, err)
		}
		exec(`UPDATE ` + table + ` SET ` + column + `='claude' WHERE ` + column + `='grok'`)
	}
	downAndUp()
}

// 0117 is the last to define agent_run_waiting: 0120 adds one name to it, and
// its rollback puts it back.
func TestMigration0120KeepsTheWaitingMessage(t *testing.T) {
	function := func(name string) string {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		_, body, found := strings.Cut(string(b), "CREATE OR REPLACE FUNCTION agent_run_waiting(")
		if !found {
			t.Fatalf("%s does not define agent_run_waiting", name)
		}
		return body
	}
	before := function("0117_study_work_model.up.sql")
	if got := strings.Replace(function("0120_grok.up.sql"), "WHEN 'grok' THEN 'Grok Build' ", "", 1); got != before {
		t.Error("0120 up changes more of agent_run_waiting than Grok's name")
	}
	if function("0120_grok.down.sql") != before {
		t.Error("0120 down does not restore 0117's agent_run_waiting")
	}
}

// The waiting message names every provider by its display name.
func TestWaitingMessageNamesEveryProvider(t *testing.T) {
	env := testutil.Setup(t)
	var def string
	if err := env.Owner.QueryRow(t.Context(), `SELECT pg_get_functiondef('agent_run_waiting'::regproc)`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	for _, p := range agent.Providers {
		if !strings.Contains(def, "WHEN '"+p.Key+"' THEN '"+p.Name+"'") {
			t.Errorf("agent_run_waiting does not name %s as %q", p.Key, p.Name)
		}
	}
}

// Every harness check takes exactly the registry's providers. runtime, agent
// and agent_run also keep 'cursor' so old rows can explain why they no
// longer run, and agent_run keeps '' for runs with no harness.
func TestHarnessChecksTakeEveryProvider(t *testing.T) {
	env := testutil.Setup(t)
	value := regexp.MustCompile(`'([^']*)'::text`)
	for name, extra := range map[string][]string{
		"coresearch_chat_cli_check":                      nil,
		"coresearch_conversation_snapshot_harness_check": nil,
		"runtime_harness_check":                          {"cursor"},
		"agent_harness_check":                            {"cursor"},
		"agent_run_harness_check":                        {"cursor", ""},
	} {
		var def string
		if err := env.Owner.QueryRow(t.Context(), `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname=$1`, name).Scan(&def); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range value.FindAllStringSubmatch(def, -1) {
			got = append(got, m[1])
		}
		want := slices.Clone(extra)
		for _, p := range agent.Providers {
			want = append(want, p.Key)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s takes %q, want %q", name, got, want)
		}
	}
}
