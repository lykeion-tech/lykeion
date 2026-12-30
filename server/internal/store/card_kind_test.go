package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"lykeion/server/internal/testutil"
)

const (
	studies   = "studies"    // must filter on kind = 'study'
	everyKind = "every kind" // studies and proofs alike
)

type sorted struct {
	group string
	refs  int // how many times the query names card
}

// cardQueries sorts every query that reads or writes card. A query whose rows
// or count a person sees as studies is studies; one that works by id, or on
// runs, machines, storage or billing, is every kind.
var cardQueries = map[string]sorted{
	// sqlc queries, by name.
	"ActiveDuplicate":               {studies, 1},
	"ActiveOriginDuplicate":         {studies, 1},
	"AnalyticsEvents":               {studies, 1},
	"AnalyticsRuns":                 {studies, 1},
	"AnalyticsUsage":                {studies, 1},
	"GetCardByNumber":               {studies, 1},
	"GithubMatchCards":              {studies, 1},
	"LabChartActiveRuns":            {studies, 1},
	"LabChartDecisions":             {studies, 1},
	"LabChartLastFinished":          {studies, 1},
	"LabChartPeople":                {studies, 1},
	"LabChartTicker":                {studies, 3},
	"LastOriginCard":                {studies, 1},
	"ListCards":                     {studies, 1},
	"ResearchStudies":               {studies, 1},
	"AgentUses":                     {everyKind, 1},
	"CardHasOnlineRuntime":          {everyKind, 1},
	"ClaimAgentRun":                 {everyKind, 2},
	"ClearDepartedMemberAssignees":  {everyKind, 1},
	"CountDecisions":                {everyKind, 1},
	"CreateCard":                    {everyKind, 2},
	"CreateProof":                   {everyKind, 1},
	"DeleteCard":                    {everyKind, 1},
	"DepartingMemberSharedRuns":     {everyKind, 1},
	"DetachResearchStudies":         {everyKind, 1},
	"GetCard":                       {everyKind, 1},
	"GetDecision":                   {everyKind, 1},
	"GiveProofTitle":                {everyKind, 2},
	"InsertReplyAgentRun":           {everyKind, 1},
	"InsertReportAgentRun":          {everyKind, 1},
	"ListDecisions":                 {everyKind, 1},
	"LockCard":                      {everyKind, 1},
	"LockRemovedHarnessQueue":       {everyKind, 1},
	"MachineGuestRuns":              {everyKind, 1},
	"OfflineRuntimesWithQueuedRuns": {everyKind, 1},
	"ProofRows":                     {everyKind, 1},
	"PushStudy":                     {everyKind, 1},
	"RuntimeDependentRuns":          {everyKind, 1},
	"RenameProof":                   {everyKind, 1},
	"SaveCardBoard":                 {everyKind, 1},
	"SaveCardFlow":                  {everyKind, 1},
	"SetCardMachine":                {everyKind, 1},
	"SetCardOrigin":                 {everyKind, 1},
	"SetCardWorkModel":              {everyKind, 1},
	"SetProofOwner":                 {everyKind, 1},
	"SetGatingLease":                {everyKind, 1},
	"StorageStudyLabels":            {everyKind, 1},
	"StudyParticipants":             {everyKind, 2},
	"TeamHasActiveUses":             {everyKind, 1},
	"TeamUses":                      {everyKind, 1},
	"UpdateCardProperties":          {everyKind, 1},

	"AddCardSpend":              {everyKind, 1},
	"LabFact":                   {everyKind, 5},
	"LabManualFact":             {everyKind, 2},
	"LabStudyDirectory":         {everyKind, 1},
	"LabStudyOpen":              {everyKind, 1},
	"SearchPrivateLabDecisions": {everyKind, 1},

	// Raw SQL in Go, by file and function.
	"internal/store/study_dates.go StudyStartDates": {studies, 1},

	// The caller names the kind; TestProofRunHistory holds the study routes to theirs.
	"internal/store/study_runs.go studyRunRows": {everyKind, 2},

	"internal/store/labindex.go LabFactRefs":            {everyKind, 2},
	"internal/store/lessons.go LessonQuestion":          {everyKind, 1},
	"internal/store/study_dates.go SetStudyPriority":    {everyKind, 1},
	"internal/store/study_dates.go SetStudyReport":      {everyKind, 1},
	"internal/store/study_dates.go SetStudyStartDate":   {everyKind, 1},
	"internal/store/study_dates.go StudyStartDate":      {everyKind, 1},
	"internal/store/study_dates.go StudyWritesReport":   {everyKind, 1},
	"internal/store/study_drafts.go CompleteStudyDraft": {everyKind, 1},

	// SQL functions and policies, as the newest migration leaves them.
	"function agent_run_laboratory":      {everyKind, 1},
	"function agent_run_waiting":         {everyKind, 2},
	"function autoresearch_drift":        {everyKind, 1},
	"function board_candidates":          {everyKind, 1},
	"function due_manual_reminders":      {everyKind, 1},
	"function proof_run_waiting":         {everyKind, 1},
	"function run_machines":              {everyKind, 1},
	"function may_answer":                {everyKind, 1},
	"function remind_manual_decision":    {everyKind, 2},
	"function unanswered_owner_comments": {everyKind, 1},
	"policy inbox_item.tenant":           {everyKind, 2},
}

var (
	sqlComment = regexp.MustCompile(`--[^\n]*|/\*(?s:.*?)\*/`)
	// A table reference with its alias, if any: FROM card c, JOIN card, UPDATE
	// ONLY card, INTO card, USING card, and card later in a comma list.
	cardRef   = regexp.MustCompile(`(?i)(?:\b(?:from|join|update|into|using)[\s(]+(?:only\s+)?|,\s*(?:only\s+)?)(?:public\.)?(?:"card"|card\b)(?:\s+(?:as\s+)?([a-z]\w*))?`)
	queryName = regexp.MustCompile(`(?m)^-- name: (\w+) `)
)

// refAliases lists the alias of each reference to card in sql.
func refAliases(sql string) []string {
	var out []string
	for _, m := range cardRef.FindAllStringSubmatch(sql, -1) {
		if strings.HasPrefix(m[0], ",") && (m[1] == "" || strings.EqualFold(m[1], "from")) {
			continue // a column list, not a table
		}
		out = append(out, m[1])
	}
	return out
}

// unfiltered lists the aliases with fewer kind = 'study' filters than references.
// The filters are counted, not proven effective: one under an OR still counts.
func unfiltered(sql string) []string {
	need := map[string]int{}
	for _, a := range refAliases(sql) {
		need[a]++
	}
	var out []string
	for a, n := range need {
		filter := `(?i)(?:^|[^.\w@])(?:` + regexp.QuoteMeta(a) + `\.)?kind\s*=\s*'study'`
		if len(regexp.MustCompile(filter).FindAllString(sql, -1)) < n {
			out = append(out, a)
		}
	}
	return out
}

// checkSorted says what is wrong between the queries found and the table.
func checkSorted(found map[string]string, table map[string]sorted) []string {
	var wrong []string
	for name, sql := range found {
		refs := len(refAliases(sql))
		if refs == 0 {
			continue
		}
		s, ok := table[name]
		switch {
		case !ok:
			wrong = append(wrong, fmt.Sprintf("%s reads card %d times and isn't sorted: studies or every kind?", name, refs))
		case s.refs != refs:
			wrong = append(wrong, fmt.Sprintf("%s names card %d times, sorted for %d: check the new one", name, refs, s.refs))
		case s.group == studies:
			if bad := unfiltered(sql); len(bad) > 0 {
				wrong = append(wrong, fmt.Sprintf("%s lists studies without kind = 'study' (alias %q)", name, bad))
			}
		}
	}
	for name := range table {
		if len(refAliases(found[name])) == 0 {
			wrong = append(wrong, name+" is sorted but no longer reads card")
		}
	}
	slices.Sort(wrong)
	return wrong
}

// splitQueries maps each sqlc query in a file to its SQL without comments.
func splitQueries(file string) map[string]string {
	out := map[string]string{}
	at := queryName.FindAllStringSubmatchIndex(file, -1)
	for i, m := range at {
		end := len(file)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		out[file[m[2]:m[3]]] = sqlComment.ReplaceAllString(file[m[0]:end], " ")
	}
	return out
}

// goStrings maps each top-level declaration in a Go file to its string
// literals, one per line, so SQL built by concatenation still reads as one text.
func goStrings(path, src string) (map[string]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, d := range f.Decls {
		name := "declarations"
		if fn, ok := d.(*ast.FuncDecl); ok {
			name = fn.Name.Name
		}
		var b strings.Builder
		ast.Inspect(d, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				s, _ := strconv.Unquote(l.Value)
				b.WriteString(s + "\n")
			}
			return true
		})
		out[path+" "+name] += b.String()
	}
	return out, nil
}

func TestEveryCardQueryIsSorted(t *testing.T) {
	const root = "../.."
	found := map[string]string{}
	files, err := filepath.Glob(root + "/pkg/db/queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("queries: %v, %d files", err, len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for name, sql := range splitQueries(string(b)) {
			found[name] = sql
		}
	}
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "generated" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			texts, err := goStrings(filepath.ToSlash(rel), string(b))
			for name, s := range texts {
				found[name] = s
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The migrated database holds the newest version of each function, view and policy.
	env := testutil.Setup(t)
	rows, err := env.Owner.Query(t.Context(), `
SELECT 'function ' || p.proname, string_agg(pg_get_functiondef(p.oid), E'\n') FROM pg_proc p
 WHERE p.pronamespace = 'public'::regnamespace AND p.prokind IN ('f', 'p') GROUP BY p.proname
UNION ALL SELECT 'view ' || viewname, definition FROM pg_views WHERE schemaname = 'public'
UNION ALL SELECT 'view ' || matviewname, definition FROM pg_matviews WHERE schemaname = 'public'
UNION ALL SELECT 'policy ' || tablename || '.' || policyname, concat_ws(E'\n', qual, with_check) FROM pg_policies WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, sql string
		if err := rows.Scan(&name, &sql); err != nil {
			t.Fatal(err)
		}
		found[name] = sqlComment.ReplaceAllString(sql, " ")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, w := range checkSorted(found, cardQueries) {
		t.Error(w)
	}
}

// The scan proves itself on samples: each unsorted form is caught.
func TestCardQueryScanCatchesUnsortedQueries(t *testing.T) {
	for _, sql := range []string{
		"SELECT * FROM card WHERE id = 1",
		"SELECT 1 FROM agent_run r LEFT JOIN\n  card AS c ON c.id = r.card_id",
		"UPDATE card SET title = ''",
		"insert into public.card (id) values (1)",
		`DELETE FROM ONLY "card"`,
		"SELECT 1 FROM agent_run r, card c WHERE c.id = r.card_id",
		"SELECT 1 FROM (card c JOIN agent_run r ON true)",
	} {
		if len(checkSorted(map[string]string{"New": sql}, nil)) != 1 {
			t.Errorf("not caught: %s", sql)
		}
	}
	for _, sql := range []string{
		"SELECT card_id FROM card_team", "SELECT a, card FROM x", "-- FROM card",
	} {
		if w := checkSorted(splitQueries("-- name: New :many\n"+sql), nil); len(w) != 0 {
			t.Errorf("%s: %v", sql, w)
		}
	}
	table := map[string]sorted{"Q": {studies, 1}}
	for sql, ok := range map[string]bool{
		"SELECT 1 FROM card c WHERE c.kind = 'study'":         true,
		"SELECT 1 FROM card WHERE kind='study'":               true,
		"SELECT 1 FROM card c":                                false,
		"SELECT 1 FROM card c JOIN x ON x.kind = 'study'":     false,
		"SELECT 1 FROM card c WHERE @kind = 'study'":          false,
		"SELECT 1 FROM card c, card d WHERE c.kind = 'study'": false, // a new reference
		"SELECT 1 FROM agent_run":                             false, // stale
	} {
		if got := len(checkSorted(map[string]string{"Q": sql}, table)) == 0; got != ok {
			t.Errorf("%s: accepted %v", sql, got)
		}
	}
	if w := checkSorted(map[string]string{"Q": "SELECT 1 FROM card c JOIN card d ON d.id = c.id WHERE c.kind = 'study'"},
		map[string]sorted{"Q": {studies, 2}}); len(w) != 1 {
		t.Errorf("one filter for two references: %v", w)
	}
	for _, body := range []string{
		"q(`SELECT 1 FROM ` + \"card\" + ` WHERE id=$1`)",
		"q(\"study\", `UPDATE card SET title=''`)",
		"a := `SELECT 1 FROM card`; b := `x`",
	} {
		src, err := goStrings("internal/x.go", "package x\nfunc F() { "+body+" }\n")
		if w := checkSorted(src, nil); err != nil || len(w) != 1 || !strings.HasPrefix(w[0], "internal/x.go F ") {
			t.Errorf("raw SQL in Go, %s: %v %v", body, w, err)
		}
	}
}
