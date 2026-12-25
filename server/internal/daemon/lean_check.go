package daemon

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	"lykeion/server/pkg/agent"
)

const (
	leanQuickLimit   = 10 * time.Minute
	leanRecheckLimit = 60 * time.Minute
	leanLibrary      = ".lake/build/lib/lean"
	maxLeanOlean     = 256 << 20
	maxLeanName      = 1024
	// maxLeanNames is well under the 1 MiB of arguments macOS allows.
	maxLeanNames = 256 << 10
	// maxLeanDeclarations is the most the server records for one check.
	maxLeanDeclarations = 1000
	// leanNoCore is how lean_report.lean exits for a file without Lean's core
	// library, whose permitted axioms could be the file's own.
	leanNoCore = 3
	// maxLeanReasons is how many declarations a rejection explains.
	maxLeanReasons = 20
	leanExport     = "check.export"
	// leanUnsandboxed is what Lean's judge says of its own sandbox, which
	// Lykeion's replaces.
	leanUnsandboxed = "WARNING: Sandbox disabled, this run is not trustworthy.\n"
)

// maxLeanExport is four times the largest export seen for a real proof.
var maxLeanExport int64 = 1_250_000_000

// leanTargets are what the judge needs exported besides the file's own names.
var leanTargets = strings.Fields("propext Quot.sound Classical.choice Quot Quot.mk Quot.lift Quot.ind Nat.add Nat.sub Nat.mul Nat.pow Nat.gcd Nat.div Nat.mod Nat.beq Nat.ble Nat.land Nat.lor Nat.xor Nat.shiftLeft Nat.shiftRight String.ofList Char.ofNat List eagerReduce Nat String String.mk Char optParam autoParam semiOutParam outParam")

// leanJudgeBroke matches a judge that exits 1, as it does for a rejection,
// because a kernel was killed or never ran, or the export was cut off.
var leanJudgeBroke = regexp.MustCompile(`exited with (12[89]|1[3-9][0-9]|[2-9][0-9]{2}|[0-9]{4,})|Error while interacting with|Invalid JSON`)

// leanLiteral matches a kernel that replayed a string literal before the
// constants it needs, which are in every export. That says nothing about the
// file, and happens again on every try: errLeanLiteral.
var leanLiteral = regexp.MustCompile(`unknown constant '(Char\.ofNat|String\.ofList)'`)

var errLeanLiteral = errors.New("a kernel can't replay the file's string literals")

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
	Messages     string // why it was rejected, then errors, goals and warnings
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

// reject puts why first: a record that is too long loses its end.
func (r *leanResult) reject(why ...string) {
	r.Accepted = false
	if n := len(why) - maxLeanReasons; n > 0 {
		why = append(why[:maxLeanReasons:maxLeanReasons], fmt.Sprintf("%d more declarations have such problems.", n))
	}
	r.Messages = strings.Join(why, "\n") + "\n" + r.Messages
}

// quickLeanCheck builds source against pair and lists what it states. An
// error is this machine's problem, never a rejection of the file.
func (d *Door) quickLeanCheck(ctx context.Context, pair envs.LeanPair, source string) (leanResult, error) {
	return d.leanCheck(ctx, pair, source, leanQuickLimit, false)
}

// recheckLean is quickLeanCheck and then Lean's own judge, which no code in
// the file can reach. Both must accept: the judge knows axioms by name only.
func (d *Door) recheckLean(ctx context.Context, pair envs.LeanPair, source string) (leanResult, error) {
	return d.leanCheck(ctx, pair, source, leanRecheckLimit, true)
}

func (d *Door) leanCheck(ctx context.Context, pair envs.LeanPair, source string, limit time.Duration, judge bool) (leanResult, error) {
	var r leanResult
	err := d.inLeanFolder(ctx, limit, func(ctx context.Context, work string, root *os.Root) (err error) {
		if r, err = d.buildLean(ctx, pair, work, root, leanFile{module: "Check", source: source, report: leanReport}); err != nil || !r.Accepted {
			return err
		}
		if err = d.listLean(ctx, pair, work, source, &r); err != nil || !r.Accepted || !judge {
			return err
		}
		return d.judgeLean(ctx, pair, work, "Check", leanNames(r.Declarations), &r)
	})
	if err != nil {
		return leanResult{}, err
	}
	return r, nil
}

// inLeanFolder runs check within limit, in a new folder that is removed
// afterwards. root is work.
func (d *Door) inLeanFolder(ctx context.Context, limit time.Duration, check func(ctx context.Context, work string, root *os.Root) error) error {
	if d.LeanTimeout != 0 {
		limit = d.LeanTimeout
	}
	ctx, stop := context.WithTimeout(ctx, limit)
	defer stop()
	work, err := os.MkdirTemp("", "lyk-lean-")
	if err != nil {
		return err
	}
	// Held until it is removed, so that no daemon's sweepLean takes it.
	// Where folders can't be locked, sweepLean removes none.
	if lock, err := lockDir(work); err == nil {
		defer lock.Close()
	}
	// Even where the file's code left folders no one may write.
	defer func() { agent.RemoveTree(work) }()
	// Lean prints resolved paths, which are cut from its messages below.
	if work, err = filepath.EvalSymlinks(work); err != nil {
		return err
	}
	// Opened before the file's code runs, which may put links in its folder's place.
	root, err := os.OpenRoot(work)
	if err != nil {
		return err
	}
	defer root.Close()
	return check(ctx, work, root)
}

// leanWork matches the folders inLeanFolder makes.
var leanWork = regexp.MustCompile(`^lyk-lean-[0-9]+$`)

// sweepLean removes what Lean checks and installs left behind when their
// daemon crashed. Several daemons may share this machine's folders: one that
// a running daemon holds stays.
func (d *daemon) sweepLean(ctx context.Context) {
	entries, _ := os.ReadDir(os.TempDir())
	for _, e := range entries {
		// A new folder is not locked yet.
		info, err := e.Info()
		if err != nil || !info.IsDir() || !leanWork.MatchString(e.Name()) || time.Since(info.ModTime()) < time.Minute {
			continue
		}
		dir := filepath.Join(os.TempDir(), e.Name())
		lock, err := lockDir(dir)
		if err != nil {
			continue
		}
		if err := agent.RemoveTree(dir); err != nil {
			slog.Warn("a Lean check's folder was left", "folder", dir, "err", err)
		}
		lock.Close()
	}
	if d.bases != nil {
		d.bases.SweepLean(ctx)
	}
}

// leanFile is a Lean file to build, and the program that reports on it.
type leanFile struct {
	module, source string
	report         string
	folders        string   // starts the names of its build and report folders
	options        []string // Lean's, for the build
	statement      bool     // whether it imports Statement, which buildStatement built
}

// buildLean builds f in its build folder and then readies its report folder,
// which the file's code never wrote: only the compiled files pass into it.
// A result that is not accepted says why Lean refused the file. root is work.
func (d *Door) buildLean(ctx context.Context, pair envs.LeanPair, work string, root *os.Root, f leanFile) (leanResult, error) {
	build, report := f.folders+"build", f.folders+"report"
	if err := leanProject(pair, filepath.Join(work, build), f.module+".lean", f.source); err != nil {
		return leanResult{}, err
	}
	if f.statement {
		if err := copyLeanCompiled(root, statementReport, build, "Statement"); err != nil {
			return leanResult{}, err
		}
	}
	var r leanResult
	var err error
	if r.Messages, r.Accepted, err = d.compileLean(ctx, pair, filepath.Join(work, build), f.module, f.options...); err != nil || !r.Accepted {
		return r, err
	}
	if err := leanProject(pair, filepath.Join(work, report), "Report.lean", f.report); err != nil {
		return leanResult{}, err
	}
	if f.statement {
		if err := copyLeanCompiled(root, statementReport, report, "Statement"); err != nil {
			return leanResult{}, err
		}
	}
	if err := copyLeanCompiled(root, build, report, f.module); err != nil {
		return leanResult{}, err
	}
	return r, nil
}

// compileLean builds the file module in dir. messages are what Lean said and,
// if it is not built, start with why.
func (d *Door) compileLean(ctx context.Context, pair envs.LeanPair, dir, module string, options ...string) (messages string, built bool, err error) {
	var stdout capped
	args := append([]string{"env", "lean"}, options...)
	stderr, exit, err := d.leanStep(ctx, pair, dir, &stdout, "lake", append(args, "-o", compiledLean(module), module+".lean")...)
	if err != nil {
		return "", false, fmt.Errorf("building the Lean file: %w", err)
	}
	messages = strings.NewReplacer(dir+"/", "", dir, ".").Replace(stdout.String() + stderr)
	if exit != 0 {
		// Lean reports on a file on stdout; Lake, elan and the sandbox fail on stderr.
		if stdout.b.Len() == 0 || leanOutOfRoom(messages) {
			return "", false, fmt.Errorf("building the Lean file: exit status %d: %s", exit, tail(strings.TrimSpace(messages)))
		}
		return "Lean could not build this file.\n" + messages, false, nil
	}
	if stdout.cut {
		return "The file prints more than 32 MiB, so its warnings can't all be read.\n" + messages, false, nil
	}
	return messages, true, nil
}

// compiledLean is where a project keeps the compiled file of module.
func compiledLean(module string) string { return leanLibrary + "/" + module + ".olean" }

// listLean lists in r what the file built from source states, from its report
// folder, and rejects it for what no judge would accept.
func (d *Door) listLean(ctx context.Context, pair envs.LeanPair, work, source string, r *leanResult) error {
	var list capped
	stderr, exit, err := d.leanStep(ctx, pair, filepath.Join(work, "report"), &list, "lake", "env", "lean", "--run", "Report.lean")
	if err == nil && exit == leanNoCore {
		r.reject("The file doesn't import Lean's core library, so its statements can't be checked.")
		return nil
	}
	if err == nil && exit != 0 {
		err = fmt.Errorf("exit status %d: %s", exit, tail(strings.TrimSpace(stderr)))
	}
	if err == nil && !list.cut {
		r.Declarations, err = leanDeclarations(list.String(), source)
	}
	if err != nil {
		return fmt.Errorf("the report on the Lean file: %w", err)
	}
	if list.cut || len(r.Declarations) > maxLeanDeclarations {
		r.Declarations = nil
		r.reject("The file states more than 1,000 things. Split it into smaller files.")
		return nil
	}
	if slices.ContainsFunc(r.Declarations, func(l records.LeanDeclaration) bool {
		return slices.ContainsFunc(append([]string{l.Name, l.FullName}, l.Axioms...), func(n string) bool { return len(n) > maxLeanName })
	}) {
		r.Declarations = nil
		r.reject("The file uses a name longer than 1,024 bytes.")
		return nil
	}
	if i := slices.IndexFunc(r.Declarations, func(l records.LeanDeclaration) bool { return !l.Exportable }); i >= 0 {
		name := r.Declarations[i].Name
		r.Declarations = nil
		r.reject("The file uses a name that can't be checked: " + name)
		return nil
	}
	// The sources are added up first: each may be the whole file.
	size, names := 0, 0
	for _, decl := range r.Declarations {
		size += len(decl.Source)
		names += len(decl.FullName)
	}
	if names > maxLeanNames {
		r.Declarations = nil
		r.reject("The file's names take more than 256 KiB. Split it into smaller files.")
		return nil
	}
	if size > records.MaxLeanDeclarationsSize || records.LeanDeclarationsSize(r.Declarations) > records.MaxLeanDeclarationsSize {
		r.Declarations = nil
		r.reject("The file states more than 1 MiB of text. Split it into smaller files.")
		return nil
	}
	var why []string
	if len(r.Declarations) == 0 {
		why = append(why, "The file states nothing to check.")
	}
	// An unfinished example leaves only a warning: Lean keeps no constant for it.
	if leanUnfinished.MatchString(r.Messages) && !slices.ContainsFunc(r.Declarations, func(l records.LeanDeclaration) bool { return l.Sorry }) {
		why = append(why, "The file has an unfinished step: it uses sorry.")
	}
	for _, decl := range r.Declarations {
		i := slices.IndexFunc(decl.Axioms, func(a string) bool { return !records.LeanAxiomsPermitted([]string{a}) })
		switch {
		case decl.Unsafe:
			why = append(why, decl.Name+" is marked unsafe, so Lean doesn't check it.")
		case decl.Sorry:
			why = append(why, decl.Name+" is unfinished: it uses sorry.")
		case i >= 0:
			why = append(why, decl.Name+" uses the axiom "+decl.Axioms[i]+", which is not permitted.")
		}
	}
	if r.Accepted = len(why) == 0; !r.Accepted {
		r.reject(why...)
	}
	return nil
}

func leanNames(decls []records.LeanDeclaration) (names []string) {
	for _, decl := range decls {
		names = append(names, decl.FullName)
	}
	return names
}

// judgeLean has Lean's own judge check names, of the module in the report
// folder, from an export, in a folder that holds nothing else, and rejects r
// if the judge does.
func (d *Door) judgeLean(ctx context.Context, pair envs.LeanPair, work, module string, names []string, r *leanResult) error {
	judge := filepath.Join(work, "judge")
	if err := os.Mkdir(judge, 0o700); err != nil {
		return err
	}
	if err := d.exportLean(ctx, pair, filepath.Join(work, "report"), module, names, filepath.Join(judge, leanExport)); err != nil {
		return err
	}
	said, accepted, err := d.runJudge(ctx, pair, judge, nil, "check", "--from-export", leanExport)
	if err != nil || accepted {
		return err
	}
	r.Messages = said + r.Messages
	r.reject("Lean's own judge rejected this file.")
	return nil
}

// errLeanMissing is an export of a name that the module doesn't have.
var errLeanMissing = errors.New("a name is missing")

// exportLean writes names of the module compiled in dir, and all they rest
// on, to the new file path.
func (d *Door) exportLean(ctx context.Context, pair envs.LeanPair, dir, module string, names []string, path string) error {
	export, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	args := append([]string{"env", "leanexport", module, "--"}, names...)
	limited := &capWriter{w: export, left: maxLeanExport}
	stderr, exit, err := d.leanStep(ctx, pair, dir, limited, "lake", append(args, leanTargets...)...)
	err = errors.Join(err, export.Close())
	// The exporter exits 0 when it can't find a name; it only says so.
	if err == nil && exit == 0 && strings.Contains(stderr, "not found in environment") {
		err = fmt.Errorf("%w: %s", errLeanMissing, tail(strings.TrimSpace(stderr)))
	} else if err == nil && (exit != 0 || stderr != "") {
		err = fmt.Errorf("exit status %d: %s", exit, tail(strings.TrimSpace(stderr)))
	}
	// A refused write may stop the exporter first, whose error doesn't say why.
	if limited.over {
		err = fmt.Errorf("it is over the limit of %d bytes", maxLeanExport)
	}
	if err != nil {
		return fmt.Errorf("exporting the Lean file: %w", err)
	}
	return nil
}

// runJudge runs one of Lake's judges on the exports in dir. said is what it
// says of a rejection. settled, if any, matches a rejection from before a
// kernel ran, which no broken kernel can have caused.
func (d *Door) runJudge(ctx context.Context, pair envs.LeanPair, dir string, settled *regexp.Regexp, args ...string) (said string, accepted bool, err error) {
	var stdout capped
	stderr, exit, err := d.leanStep(ctx, pair, dir, &stdout, "lake", append(args, "--paranoid", "--inadvisably-no-sandbox")...)
	if err != nil {
		return "", false, fmt.Errorf("Lean's judge: %w", err)
	}
	if exit == 0 {
		return "", true, nil
	}
	said = strings.NewReplacer(leanUnsandboxed, "", dir+"/", "", dir, ".").Replace(stdout.String() + stderr)
	if exit == 1 && settled != nil && settled.MatchString(said) {
		return said, false, nil
	}
	if leanLiteral.MatchString(said) {
		return "", false, fmt.Errorf("Lean's judge: %w: %s", errLeanLiteral, tail(strings.TrimSpace(said)))
	}
	// The judge names each kernel on stdout before it runs it.
	if exit != 1 || stdout.b.Len() == 0 || strings.Contains(said, outputCut) || leanJudgeBroke.MatchString(said) || leanOutOfRoom(said) {
		return "", false, fmt.Errorf("Lean's judge: exit status %d: %s", exit, tail(strings.TrimSpace(said)))
	}
	return said, false, nil
}

// leanStep runs one of the pair's programs in the sandbox, offline, in dir,
// the only folder it may write; it reads the pair. Folders beside dir are
// hidden from it. A step that was killed, ran out of time or never
// started is an error; any other exit is the caller's to judge.
func (d *Door) leanStep(ctx context.Context, pair envs.LeanPair, dir string, stdout io.Writer, name string, args ...string) (stderr string, exit int, err error) {
	if err := d.sandboxReady(); err != nil {
		return "", 0, err
	}
	// Looked for here: a sandbox that can't find it exits like a failed build.
	program := filepath.Join(pair.Dir, "elan", "bin", name)
	if _, err := os.Stat(program); err != nil {
		return "", 0, err
	}
	policy := sandbox.Policy{NoNetwork: true, Write: []string{dir}, Read: []string{pair.Dir},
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

// copyLeanCompiled copies module's compiled files between two project folders
// in root. A file that starts with module compiles into two more.
func copyLeanCompiled(root *os.Root, from, to, module string) error {
	for _, suffix := range []string{"", ".server", ".private"} {
		name := compiledLean(module) + suffix
		err := copyLeanFile(root, from+"/"+name, to+"/"+name)
		if err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return fmt.Errorf("reading the compiled Lean file: %w", err)
		}
	}
	return nil
}

// copyLeanFile copies a file within root. A file's code may have left anything
// in its place: only a regular file is copied, and no link leads out of root.
func copyLeanFile(root *os.Root, from, to string) error {
	name := filepath.Base(from)
	if fi, err := root.Lstat(from); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	in, err := root.OpenFile(from, os.O_RDONLY|scriptOpen, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if fi, err := in.Stat(); err != nil {
		return err
	} else if !fi.Mode().IsRegular() || fi.Size() > maxLeanOlean {
		return fmt.Errorf("%s is not a regular file of at most 256 MiB", name)
	}
	out, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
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
			Unsafe          bool
			Exportable      *bool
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
		if in.Exportable == nil {
			return nil, errors.New("invalid report: a declaration lacks exportable")
		}
		var text string
		if !in.Unplaced {
			text = source[starts[in.First-1] : starts[in.Last]-1]
		}
		decls = append(decls, records.LeanDeclaration{Name: in.User, FullName: in.Name, Doc: in.Doc, Source: text,
			Sorry: slices.Contains(in.Axioms, "sorryAx"), Axioms: in.Axioms, Unsafe: in.Unsafe, Exportable: *in.Exportable})
	}
	return decls, nil
}
