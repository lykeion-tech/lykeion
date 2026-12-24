package daemon

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/daemon/sandbox"
	"lykeion/server/internal/records"
)

const (
	leanQuickLimit = 10 * time.Minute
	leanLibrary    = ".lake/build/lib/lean"
	leanCompiled   = leanLibrary + "/Check.olean"
	maxLeanOlean   = 256 << 20
	maxLeanName    = 1024
	// maxLeanDeclarations is the most the server records for one check.
	maxLeanDeclarations = 1000
	// leanNoCore is how lean_report.lean exits for a file without Lean's core
	// library, whose permitted axioms could be the file's own.
	leanNoCore = 3
)

// leanReport lists a compiled file's declarations. It imports the file as
// data, never under the file's own syntax, whose macros could change the list.
// Code in the file can still alter its own compiled output while it builds,
// so a quick check is never final; only the recheck is.
//
//go:embed lean_report.lean
var leanReport string

// leanUnfinished matches Lean's warning for a sorry, however it quotes the word.
var leanUnfinished = regexp.MustCompile(`declaration uses \W?sorry`)

type leanResult struct {
	Accepted     bool
	Messages     string // errors, goals, warnings, then why it was rejected
	Declarations []records.LeanDeclaration
}

func (r leanResult) output() string {
	if r.Accepted {
		return records.LeanAccepted + "\n"
	}
	return records.LeanRejected + "\n"
}

func (r leanResult) exit() int {
	if r.Accepted {
		return 0
	}
	return 1
}

func (r *leanResult) reject(why string) {
	r.Accepted = false
	if r.Messages != "" && !strings.HasSuffix(r.Messages, "\n") {
		r.Messages += "\n"
	}
	r.Messages += why + "\n"
}

// quickLeanCheck builds source against pair and lists what it states. An
// error is this machine's problem, never a rejection of the file.
func (d *Door) quickLeanCheck(ctx context.Context, pair envs.LeanPair, source string) (leanResult, error) {
	limit := d.LeanTimeout
	if limit == 0 {
		limit = leanQuickLimit
	}
	ctx, stop := context.WithTimeout(ctx, limit)
	defer stop()
	work, err := os.MkdirTemp("", "lyk-lean-")
	if err != nil {
		return leanResult{}, err
	}
	defer os.RemoveAll(work)
	// Lean prints resolved paths, which are cut from its messages below.
	if work, err = filepath.EvalSymlinks(work); err != nil {
		return leanResult{}, err
	}
	// Opened before the file's code runs, which may put links in its folder's place.
	root, err := os.OpenRoot(work)
	if err != nil {
		return leanResult{}, err
	}
	defer root.Close()

	build := filepath.Join(work, "build")
	if err := leanProject(pair, build, "Check.lean", source); err != nil {
		return leanResult{}, err
	}
	var stdout capped
	stderr, exit, err := d.leanStep(ctx, pair, build, nil, &stdout, "lake", "env", "lean", "-o", leanCompiled, "Check.lean")
	if err != nil {
		return leanResult{}, fmt.Errorf("building the Lean file: %w", err)
	}
	r := leanResult{Messages: strings.NewReplacer(build+"/", "", build, ".").Replace(stdout.String() + stderr)}
	if exit != 0 {
		// Lean reports on a file on stdout; Lake, elan and the sandbox fail on stderr.
		if stdout.b.Len() == 0 || leanOutOfRoom(r.Messages) {
			return leanResult{}, fmt.Errorf("building the Lean file: exit status %d: %s", exit, tail(strings.TrimSpace(r.Messages)))
		}
		r.reject("Lean could not build this file.")
		return r, nil
	}

	// The report runs in a folder the file's code never wrote; only the
	// compiled files pass into it.
	report := filepath.Join(work, "report")
	if err := leanProject(pair, report, "Report.lean", leanReport); err != nil {
		return leanResult{}, err
	}
	// A file that starts with module compiles into two more.
	for _, suffix := range []string{"", ".server", ".private"} {
		err := copyLeanCompiled(root, leanCompiled+suffix)
		if err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return leanResult{}, fmt.Errorf("reading the compiled Lean file: %w", err)
		}
	}
	var list capped
	stderr, exit, err = d.leanStep(ctx, pair, report, nil, &list, "lake", "env", "lean", "--run", "Report.lean")
	if err == nil && exit == leanNoCore {
		r.reject("The file doesn't import Lean's core library, so its statements can't be checked.")
		return r, nil
	}
	if err == nil && exit != 0 {
		err = fmt.Errorf("exit status %d: %s", exit, tail(strings.TrimSpace(stderr)))
	}
	if err == nil && !list.cut {
		r.Declarations, err = leanDeclarations(list.String(), source)
	}
	if err != nil {
		return leanResult{}, fmt.Errorf("the report on the Lean file: %w", err)
	}
	if list.cut || len(r.Declarations) > maxLeanDeclarations {
		r.Declarations = nil
		r.reject("The file states more than 1,000 things. Split it into smaller files.")
		return r, nil
	}
	if slices.ContainsFunc(r.Declarations, func(l records.LeanDeclaration) bool {
		return slices.ContainsFunc(append([]string{l.Name, l.FullName}, l.Axioms...), func(n string) bool { return len(n) > maxLeanName })
	}) {
		r.Declarations = nil
		r.reject("The file uses a name longer than 1,024 bytes.")
		return r, nil
	}
	r.Accepted = true
	if len(r.Declarations) == 0 {
		r.reject("The file states nothing to check.")
	}
	// An unfinished example leaves only a warning: Lean keeps no constant for it.
	if leanUnfinished.MatchString(r.Messages) && !slices.ContainsFunc(r.Declarations, func(l records.LeanDeclaration) bool { return l.Sorry }) {
		r.reject("The file has an unfinished step: it uses sorry.")
	}
	for _, decl := range r.Declarations {
		if decl.Sorry {
			r.reject(decl.Name + " is unfinished: it uses sorry.")
		}
		for _, a := range decl.Axioms {
			if a != "sorryAx" && !records.LeanAxiomsPermitted([]string{a}) {
				r.reject(decl.Name + " uses the axiom " + a + ", which is not permitted.")
			}
		}
	}
	return r, nil
}

// leanStep runs one of the pair's programs in the sandbox, offline, in dir,
// the only folder it may write; it reads the pair and read. Folders beside
// dir are hidden from it. A step that was killed, ran out of time or never
// started is an error; any other exit is the caller's to judge.
func (d *Door) leanStep(ctx context.Context, pair envs.LeanPair, dir string, read []string, stdout io.Writer, name string, args ...string) (stderr string, exit int, err error) {
	if err := d.sandboxReady(); err != nil {
		return "", 0, err
	}
	// Looked for here: a sandbox that can't find it exits like a failed build.
	program := filepath.Join(pair.Dir, "elan", "bin", name)
	if _, err := os.Stat(program); err != nil {
		return "", 0, err
	}
	policy := sandbox.Policy{NoNetwork: true, Write: []string{dir}, Read: append([]string{pair.Dir}, read...),
		Home: d.policy.Home, Hidden: d.policy.Hidden, StrictRead: d.policy.StrictRead,
		RestrictedRoots: append(slices.Clone(d.policy.RestrictedRoots), filepath.Dir(dir))}
	cmd, err := d.commandIn(ctx, policy, program, args...)
	if err != nil {
		return "", 0, err
	}
	defer sandbox.CloseCommand(cmd)
	var errs capped
	cmd.Dir, cmd.Env = dir, append(pair.Env(), "HOME="+dir, "TMPDIR="+dir)
	cmd.Stdout, cmd.Stderr = stdout, &errs
	cmd.Cancel = func() error { killGroup(cmd); return nil }
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	// what the file's code left running ends with the step
	killGroup(cmd)
	if ctx.Err() != nil {
		return "", 0, ctx.Err()
	}
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		return "", 0, err
	}
	// ExitCode is -1 for a signal; 128 and up is a child's, passed on.
	if exit = cmd.ProcessState.ExitCode(); exit < 0 || exit >= 128 {
		return "", 0, fmt.Errorf("%s was stopped: %w: %s", name, err, tail(errs.String()))
	}
	return errs.String(), exit, nil
}

// leanOutOfRoom reports whether a failed step ran out of disk or memory,
// which Lean exits 1 for, as it does for a wrong proof.
func leanOutOfRoom(messages string) bool {
	messages = strings.ToLower(messages)
	return strings.Contains(messages, "no space left on device") || strings.Contains(messages, "internal panic: out of memory")
}

// leanProject makes dir a Lake project of pair holding the file name.
func leanProject(pair envs.LeanPair, dir, name, content string) error {
	files, err := pair.Project("Check")
	if err != nil {
		return err
	}
	files[name] = content
	if err := os.MkdirAll(filepath.Join(dir, leanLibrary), 0o700); err != nil {
		return err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// copyLeanCompiled copies the compiled file name from the build folder to
// the report's, both in root. The file's code may have left anything in its
// place: only a regular file is copied, and no link leads out of root.
func copyLeanCompiled(root *os.Root, name string) error {
	from := "build/" + name
	if fi, err := root.Lstat(from); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Base(name))
	}
	in, err := root.OpenFile(from, os.O_RDONLY|scriptOpen, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if fi, err := in.Stat(); err != nil {
		return err
	} else if !fi.Mode().IsRegular() || fi.Size() > maxLeanOlean {
		return fmt.Errorf("%s is not a regular file of at most 256 MiB", filepath.Base(name))
	}
	out, err := root.OpenFile("report/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// Limited too: the file may still be growing.
	_, err = io.Copy(out, io.LimitReader(in, maxLeanOlean))
	return errors.Join(err, out.Close())
}

// leanDeclarations reads the report's JSON lines, whose names and positions
// come from the file's own compiled output. It stops once there are more than
// maxLeanDeclarations, and each Source shares source's memory.
func leanDeclarations(report, source string) ([]records.LeanDeclaration, error) {
	// starts holds where each line begins, and where one after the last would.
	starts := []int{0}
	for line := range strings.SplitSeq(source, "\n") {
		starts = append(starts, starts[len(starts)-1]+len(line)+1)
	}
	var decls []records.LeanDeclaration
	for dec := json.NewDecoder(strings.NewReader(report)); len(decls) <= maxLeanDeclarations; {
		var in struct {
			Name, User, Doc string
			First, Last     int
			Unplaced        bool // no source position, so first and last are 0
			Axioms          []string
		}
		if err := dec.Decode(&in); err == io.EOF {
			return decls, nil
		} else if err != nil {
			return nil, fmt.Errorf("invalid report: %w", err)
		}
		placed := in.First >= 1 && in.First <= in.Last && in.Last < len(starts)
		if in.Unplaced {
			placed = in.First == 0 && in.Last == 0
		}
		if !placed || in.Name == "" || in.User == "" || in.Axioms == nil || slices.Contains(in.Axioms, "") {
			return nil, errors.New("invalid report: a declaration's name, lines or axioms make no sense")
		}
		var text string
		if !in.Unplaced {
			text = source[starts[in.First-1] : starts[in.Last]-1]
		}
		decls = append(decls, records.LeanDeclaration{Name: in.User, FullName: in.Name, Doc: in.Doc, Source: text,
			Sorry: slices.Contains(in.Axioms, "sorryAx"), Axioms: in.Axioms})
	}
	return decls, nil
}
