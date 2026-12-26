package handler

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"lykeion/server/internal/pack"
	"lykeion/server/internal/proof"
	"lykeion/server/internal/records"
)

// record files a server's record of the lab's proof.
func (l *proofLab) record(t *testing.T, kind, key, column string, body any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	l.s.mustUpdate(t, `INSERT INTO record (id, workspace_id, card_id, board_column, round, kind, role, key, body) VALUES ($1, $2, $3, $4, 1, $5, 'leader', $6, $7)`,
		id, l.ws, l.card, column, kind, key, b)
	return id
}

const acceptedSolution = "import Statement\n\n/-- Lean's own. -/\ntheorem Lykeion.result : Statement := trivial\n"

// settle gives the lab's proof an approved statement, an accepted recheck, a
// later check of another file, and result.
func (l *proofLab) settle(t *testing.T, result string) {
	t.Helper()
	l.record(t, "proof_check", "check:1", "hypotheses", statementCheck())
	l.approve(t, checkedStatement, "check:1")
	l.s.mustUpdate(t, `UPDATE proof SET approved_by = $2, result = $3 WHERE card_id = $1`, l.card, l.s.userID(t, l.jwt), result)
	good, later := proofCheck(), proofCheck()
	good.Solution, later.Solution = acceptedSolution, "import Statement\n-- not rechecked\n"
	good.Messages = "/Users/someone/Solution.lean:1:0: a note"
	l.record(t, "proof_check", "check:2", "experimentation", good)
	l.record(t, "proof_recheck", "recheck:1", "validation", records.ProofRecheck{Verdict: "accepted", StatementSHA256: records.StatementSHA256(checkedStatement), SolutionSHA256: records.StatementSHA256(acceptedSolution)})
	l.record(t, "proof_check", "check:3", "experimentation", later)
	l.s.mustUpdate(t, `UPDATE card SET board_column = 'done', state = 'done' WHERE id = $1`, l.card)
}

// download asks for one of the proof's files, as an app does.
func (l *proofLab) download(t *testing.T, token, ws, file string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest("GET", l.s.URL+"/api/proofs/"+l.card+"/"+file, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Workspace-ID", ws)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, res.Header, b
}

func unzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(text)
	}
	return files
}

func TestProofDownload(t *testing.T) {
	for result, final := range map[string]string{"proved": "theorem Lykeion.result : _root_.Statement := sorry", "disproved": "theorem Lykeion.result : ¬ _root_.Statement := sorry"} {
		l := newProofLab(t)
		l.settle(t, result)
		l.s.mustUpdate(t, `UPDATE card SET title = $2 WHERE id = $1`, l.card, "../Primes: \"go\"\r\non/è")
		code, h, b := l.download(t, l.jwt, l.ws, "lean.zip")
		if code != 200 || h.Get("Content-Type") != "application/zip" {
			t.Fatalf("%s: %d %s", result, code, b)
		}
		if _, p, err := mime.ParseMediaType(h.Get("Content-Disposition")); err != nil || p["filename"] != "proof-1-primes-go-on-è.zip" {
			t.Fatalf("name: %q %v", p["filename"], err)
		}
		files := unzip(t, b)
		if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, []string{"Challenge.lean", "README.md", "Solution.lean", "Statement.lean", "comparator.json", "lakefile.toml", "lean-toolchain"}) {
			t.Fatalf("files: %q", got)
		}
		for name, text := range files {
			if strings.Contains(text, "/Users") || strings.Contains(text, "/home") {
				t.Errorf("%s names a machine's path:\n%s", name, text)
			}
		}
		if files["Statement.lean"] != checkedStatement || files["Solution.lean"] != acceptedSolution || files["comparator.json"] != records.ComparatorConfig ||
			files["lean-toolchain"] != proof.Default.LeanVersion+"\n" || !strings.Contains(files["Challenge.lean"], final) {
			t.Fatalf("%q", files)
		}
		for _, want := range []string{`git = "https://github.com/leanprover-community/mathlib4.git"`, `rev = "` + proof.Default.MathlibCommit + `"`, "autoImplicit = false"} {
			if !strings.Contains(files["lakefile.toml"], want) {
				t.Errorf("lakefile.toml has no %s", want)
			}
		}
		if !strings.Contains(files["README.md"], "\n    lake comparator --paranoid\n") {
			t.Errorf("README.md:\n%s", files["README.md"])
		}

		code, h, b = l.download(t, l.jwt, l.ws, "summary.md")
		if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/markdown") {
			t.Fatalf("summary: %d %s", code, b)
		}
		label := map[string]string{"proved": "Proved", "disproved": "Disproved"}[result]
		for _, want := range []string{"# Proof #1: " + label + "\n", "\n    Primes go on.\n", "\n    def Statement : Prop := True\n", proof.Default.LeanVersion, proof.Default.MathlibCommit,
			"The final theorem was compared with the approved statement. The steps are shown as the agent wrote them."} {
			if !strings.Contains(string(b), want) {
				t.Errorf("summary has no %q:\n%s", want, b)
			}
		}

		// Nobody else reads them.
		stranger := l.s.signIn(t, "stranger@lab.org")
		theirs := l.s.workspace(t, stranger, "theirs")
		for _, ws := range []string{l.ws, theirs.ID} {
			if code, _, _ := l.download(t, stranger, ws, "lean.zip"); code != 404 && code != 403 {
				t.Errorf("a stranger: %d", code)
			}
		}
	}
}

func TestDownloadNeedsAResult(t *testing.T) {
	l := newProofLab(t)
	want := func(when string, zip, summary int) {
		t.Helper()
		for file, want := range map[string]int{"lean.zip": zip, "summary.md": summary} {
			if code, _, b := l.download(t, l.jwt, l.ws, file); code != want {
				t.Errorf("%s, %s: %d %s, want %d", when, file, code, b, want)
			}
		}
	}
	want("at the start", 409, 409)
	l.settle(t, "")
	want("an accepted solution with no result yet", 409, 409)
	l.s.mustUpdate(t, `UPDATE card SET ending = 'withdrawn' WHERE id = $1`, l.card)
	want("stopped", 409, 409)
	l.s.mustUpdate(t, `UPDATE proof SET result = 'not_settled' WHERE card_id = $1`, l.card)
	want("not settled", 409, 200)
	_, _, b := l.download(t, l.jwt, l.ws, "summary.md")
	if s := string(b); !strings.HasPrefix(s, "# Proof #1: Not settled\n") || !strings.Contains(s, "This proof was ended without a result. The statement is neither proved nor disproved") || strings.Contains(s, "was compared") {
		t.Errorf("summary:\n%s", s)
	}
	study := l.s.idleCard(t, l.jwt, l.ws, "A study")
	l.card = study.ID
	want("a study", 404, 404)
}

// A proof's two files go into a study by the ordinary attachment routes, both
// or neither, by any member.
func TestAProofsFilesAttachToAStudy(t *testing.T) {
	l := newProofLab(t)
	l.settle(t, "proved")
	member := l.s.member(t, l.jwt, l.ws, "colleague@lab.org", "member")
	study := l.s.idleCard(t, l.jwt, l.ws, "Primes in progressions")
	l.s.mustUpdate(t, `UPDATE card SET board_column = 'done', state = 'done' WHERE id = $1`, study.ID)
	var ids []string
	for file, name := range map[string]string{"lean.zip": "proof-1.zip", "summary.md": "proof-1-summary.md"} {
		code, _, b := l.download(t, member, l.ws, file)
		if code != 200 {
			t.Fatalf("%s: %d %s", file, code, b)
		}
		ids = append(ids, l.s.uploadData(t, member, l.ws, name, b))
	}
	path := "/api/cards/" + study.ID + "/attachments"
	attached := func() int { return l.s.count(t, `SELECT count(*) FROM attachment WHERE card_id = $1`, study.ID) }
	if code := l.s.call(t, "POST", path, member, l.ws, map[string]any{"attachment_ids": []string{ids[0], uuid.NewString()}}, nil); code == 200 || attached() != 0 {
		t.Fatalf("one unknown file: %d, %d attached", code, attached())
	}
	if code := l.s.call(t, "POST", path, member, l.ws, map[string]any{"attachment_ids": ids}, nil); code != 200 || attached() != 2 {
		t.Fatalf("attach: %d, %d attached", code, attached())
	}
}

// The dashboard starts a proof from a study's file of up to this many bytes.
func TestAProofTakesALongLeanFile(t *testing.T) {
	s := newServer(t)
	s.H.Shipped = pack.Shipped()
	s.H.Engine = nil
	tok := s.signIn(t, "pi@lab.org")
	w := s.workspace(t, tok, "long-file")
	text := make([]byte, (1<<20-8<<10)/2)
	if _, err := rand.Read(text); err != nil {
		t.Fatal(err)
	}
	asked := hex.EncodeToString(text)[2:] // JSON adds two quotes
	code, v, e := s.newProof(t, tok, w.ID, map[string]any{"asked": asked, "asked_in": "lean"})
	if code != 201 || v.Asked != asked {
		t.Fatalf("a long file: %d %s, %d bytes kept", code, e, len(v.Asked))
	}
}
