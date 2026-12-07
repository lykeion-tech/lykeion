package migrations_test

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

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
