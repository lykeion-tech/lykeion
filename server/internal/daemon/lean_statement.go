package daemon

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/bidi"
	"golang.org/x/text/unicode/norm"

	"lykeion/server/internal/daemon/envs"
	"lykeion/server/internal/records"
)

// maxStatement is the most a statement or examples file may hold.
const maxStatement = 256 << 10

// leanStatement lists a file's commands without running any of its code.
//
//go:embed lean_statement.lean
var leanStatement string

// latinLooking are the Greek letters drawn like Latin ones. Ι is also Mathlib's
// notation for Set.uIoc, which a file can write instead.
const latinLooking = "οΑΒΕΖΗΙΚΜΝΟΡΤΥΧϲϳϹ"

// proofScopes are the commands besides declarations that a file may hold.
var proofScopes = []string{"import", "namespace", "section", "end", "open", "variable"}

// parseStatement lists the commands of a proof's statement, or of its examples,
// before anything in it runs. refused says why the file may not be used, and
// then entries is nil; an error is this machine's problem. work is an existing
// folder with its links resolved.
//
// The examples' import of Statement is not followed, which leaves the caller two
// things to refuse. Examples that don't repeat the statement's own imports: a
// word that only those make special is read here as a plain name. And examples
// where any open resolves to more namespaces with the statement loaded than
// without it, which is when it has one of the open's Also: Lean opens them all
// without a warning, so a name may mean the statement's.
func (d *Door) parseStatement(ctx context.Context, pair envs.LeanPair, work, source string, examples bool) (entries []records.ProofEntry, refused []string, err error) {
	if len(source) > maxStatement {
		return nil, []string{"The file is larger than 256 KiB."}, nil
	}
	if refused := unreadable(source); refused != nil {
		return nil, refused, nil
	}
	dir, err := os.MkdirTemp(work, "parse-")
	if err != nil {
		return nil, nil, err
	}
	if err := leanProject(pair, dir, "Parse.lean", leanStatement); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "source.txt"), []byte(source), 0o600); err != nil {
		return nil, nil, err
	}
	mode := "statement"
	if examples {
		mode = "examples"
	}
	var stdout capped
	stderr, exit, err := d.leanStep(ctx, pair, dir, &stdout, "lake", "env", "lean", "--run", "Parse.lean", mode)
	said := stderr
	if err != nil {
		said = err.Error()
	}
	// Only the file's own nesting takes the parser this deep.
	if ctx.Err() == nil && (strings.Contains(said, "Stack overflow detected") || strings.Contains(said, "deep recursion was detected")) {
		return nil, []string{"The file is nested too deeply to be read."}, nil
	}
	if err == nil && exit != 0 {
		err = fmt.Errorf("exit status %d: %s", exit, tail(strings.TrimSpace(stderr)))
	}
	if err == nil {
		entries, refused, err = statementEntries(stdout.String(), source)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading the Lean file: %w", err)
	}
	return entries, refused, nil
}

// unreadable names what in source a person could not see on the page, would see
// in another order than Lean reads it, or could take for another character.
func unreadable(source string) (refused []string) {
	line := 1
	for i, r := range source {
		switch {
		case r == '\n':
			line++
		case r == utf8.RuneError && !strings.HasPrefix(source[i:], "\uFFFD"):
			return append(refused, fmt.Sprintf("Line %d is not valid UTF-8 text.", line))
		case r != '\t' && (unicode.In(r, unicode.C, unicode.Zl, unicode.Zp, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) || r == '\u2800'):
			refused = append(refused, fmt.Sprintf("Line %d has an invisible character: %U.", line, r))
		case r != ' ' && unicode.Is(unicode.Zs, r):
			refused = append(refused, fmt.Sprintf("Line %d has a space that isn't a plain one: %U.", line, r))
		case rightToLeft(r):
			refused = append(refused, fmt.Sprintf("Line %d has a right-to-left character: %U.", line, r))
		case strings.ContainsRune(latinLooking, r):
			refused = append(refused, fmt.Sprintf("Line %d has a Greek letter drawn like a Latin one: %U.", line, r))
		default:
			// The letter with the accents after it, which only together may differ.
			letter := source[i:][:norm.NFC.NextBoundaryInString(source[i:], true)]
			if !norm.NFC.IsNormalString(letter) {
				refused = append(refused, fmt.Sprintf("Line %d has text that isn't in Unicode's normal form (NFC): %s.", line, strings.Trim(fmt.Sprintf("%U", []rune(letter)), "[]")))
			}
		}
		if len(refused) == maxLeanReasons {
			break
		}
	}
	return refused
}

func rightToLeft(r rune) bool {
	p, _ := bidi.LookupRune(r)
	return slices.Contains([]bidi.Class{bidi.R, bidi.AL, bidi.AN}, p.Class())
}

// statementEntries reads the parser's JSON lines. Each entry's Source is cut
// from source itself, up to where the next begins.
func statementEntries(output, source string) (entries []records.ProofEntry, refused []string, err error) {
	from := 0
	for dec := json.NewDecoder(strings.NewReader(output)); ; {
		var in struct {
			Kind, Name, Doc, Refused string
			Line, End                int
			Also                     []string
		}
		if err := dec.Decode(&in); err == io.EOF && refused != nil {
			return nil, refused, nil
		} else if err != nil {
			// An accepted file's list ends with the end of the file.
			return nil, nil, fmt.Errorf("invalid list of commands: %w", err)
		}
		e := records.ProofEntry{Kind: in.Kind, Name: in.Name, Doc: strings.TrimSpace(in.Doc), Also: in.Also}
		switch {
		case in.Refused != "":
			refused = append(refused, fmt.Sprintf("Line %d: %s", in.Line, strings.Join(strings.Fields(in.Refused), " ")))
		case in.Kind == "" && in.End == len(source):
			if refused != nil {
				return nil, refused, nil
			}
			if !slices.ContainsFunc(entries, records.ProofEntry.Declares) {
				return nil, []string{"The file states nothing."}, nil
			}
			entries[len(entries)-1].Source += strings.TrimRight(source[from:], " \t\n")
			return entries, nil, nil
		case !e.Declares() && !slices.Contains(proofScopes, in.Kind), in.End <= from, in.End > len(source):
			return nil, nil, errors.New("invalid list of commands: a command's kind or end makes no sense")
		default:
			end := in.End
			// A comment that ends the command's last line belongs to it.
			if rest, _, _ := strings.Cut(source[end:], "\n"); strings.HasPrefix(strings.TrimLeft(rest, " \t"), "--") {
				end += len(rest)
			}
			e.Source = strings.TrimRight(source[from:end], " \t\n")
			// Blank lines go; the first line's own indentation stays.
			lead := e.Source[:len(e.Source)-len(strings.TrimLeft(e.Source, " \t\n"))]
			e.Source = e.Source[strings.LastIndexByte(lead, '\n')+1:]
			from = end
			entries = append(entries, e)
			if e.Declares() && e.Doc == "" {
				refused = append(refused, fmt.Sprintf("Line %d: %s has no doc comment. Say in plain words what it means, in /-- … -/ right above it.", in.Line, strings.TrimSpace(e.Kind+" "+e.Name)))
			}
		}
		if len(refused) == maxLeanReasons {
			return nil, refused, nil
		}
	}
}
