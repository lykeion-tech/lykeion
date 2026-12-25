package envs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lykeion/server/internal/records"
)

// LeanPair is an installed toolchain and Mathlib revision. Revision is what
// the pair was installed under, a tag or a hash; Commit is what Mathlib is at.
type LeanPair struct{ Dir, Toolchain, Revision, Commit string }

// LeanPair is the study's selected pair; false when it has none.
func (s *Study) LeanPair() (LeanPair, bool, error) {
	if s.Run != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.loadLean(ctx); err != nil {
			return LeanPair{}, false, err
		}
	}
	dir := s.selectedLean()
	if dir == "" {
		return LeanPair{}, false, nil
	}
	p, err := s.Bases.LeanPairAt(dir)
	return p, err == nil, err
}

// LeanPairAt identifies the ready pair at dir.
func (b *Bases) LeanPairAt(dir string) (LeanPair, error) {
	toolchain, err := b.checkedLean(dir)
	if err != nil {
		return LeanPair{}, err
	}
	// The checkout is detached, so HEAD holds the commit itself.
	head, err := os.ReadFile(filepath.Join(dir, "mathlib", ".git", "HEAD"))
	if err != nil {
		return LeanPair{}, err
	}
	commit := strings.TrimSpace(string(head))
	if !gitCommitPattern.MatchString(commit) {
		return LeanPair{}, errors.New("Lean pair's Mathlib has no full commit")
	}
	_, revision, _ := strings.Cut(filepath.Base(dir), "@")
	return LeanPair{Dir: dir, Toolchain: toolchain, Revision: revision, Commit: commit}, nil
}

// Checks reports whether the pair can check proofs: its Lean is recent enough
// and its Mathlib is known to be a released one.
func (p LeanPair) Checks() bool {
	return records.LeanChecks(p.Toolchain) && strings.HasPrefix(filepath.Base(p.Dir), leanReleased)
}

// Packages is the run's package list; records compare it byte for byte.
func (p LeanPair) Packages() string {
	return "# lean base\n" + p.Toolchain + "\n" + p.Revision + "\n" + p.Commit + "\n\n# lean study\n\n"
}

// ParseLeanPackages reads a Packages list back, without Dir.
func ParseLeanPackages(list string) (LeanPair, error) {
	invalid := errors.New("not a Lean package list")
	lines := strings.Split(list, "\n")
	if len(lines) < 4 {
		return LeanPair{}, invalid
	}
	p := LeanPair{Toolchain: lines[1], Revision: lines[2], Commit: lines[3]}
	if _, err := leanPair(p.Toolchain, p.Revision); err != nil || p.Revision == "" || !gitCommitPattern.MatchString(p.Commit) || p.Packages() != list {
		return LeanPair{}, invalid
	}
	return p, nil
}

// leanAt finds a ready pair of toolchain whose Mathlib is at commit, under
// whichever revision it was installed. Where toolchain can check proofs, so
// can the pair.
func (b *Bases) leanAt(toolchain, commit string) (LeanPair, bool) {
	slug, err := leanPair(toolchain, commit)
	if err != nil || !gitCommitPattern.MatchString(commit) {
		return LeanPair{}, false
	}
	root := filepath.Join(b.Dir, "lean")
	// No folder yet means no pairs.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !strings.HasPrefix(strings.TrimPrefix(e.Name(), leanReleased), strings.TrimSuffix(slug, commit)) {
			continue
		}
		// A folder that is not a ready pair is passed over.
		if p, err := b.LeanPairAt(filepath.Join(root, e.Name())); err == nil && p.Commit == commit && p.Checks() == records.LeanChecks(toolchain) {
			return p, true
		}
	}
	return LeanPair{}, false
}

// HasLean reports whether a pair of toolchain at commit is installed.
func (b *Bases) HasLean(toolchain, commit string) bool {
	_, ok := b.leanAt(toolchain, commit)
	return ok
}

// ReadyLeanPairs lists the installed pairs that can check proofs, as last
// read, and is nil until then. Reading them may mount each one, so a call only
// starts the next read.
func (b *Bases) ReadyLeanPairs() []LeanPair {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.readingLean {
		b.readingLean = true
		go func() {
			pairs := b.readLeanPairs()
			b.mu.Lock()
			defer b.mu.Unlock()
			b.leanPairs, b.readingLean = pairs, false
		}()
	}
	return b.leanPairs
}

func (b *Bases) readLeanPairs() []LeanPair {
	root := filepath.Join(b.Dir, "lean")
	entries, _ := os.ReadDir(root)
	out := []LeanPair{}
	for _, e := range entries {
		if p, err := b.LeanPairAt(filepath.Join(root, e.Name())); err == nil && p.Checks() {
			out = append(out, p)
		}
	}
	return out
}

// EnsureLeanPair gives a ready pair at exactly want's commit: any installed
// one, else one installed under want's revision or, when that has moved, by
// the commit itself. The pair keeps want's revision, so that its package list
// is the recorded one; Dir and Commit are what was checked.
func (b *Bases) EnsureLeanPair(ctx context.Context, want LeanPair) (LeanPair, error) {
	if !gitCommitPattern.MatchString(want.Commit) {
		return LeanPair{}, errors.New("mathlib commit must be 40 hexadecimal characters")
	}
	if _, err := leanPair(want.Toolchain, want.Revision); err != nil {
		return LeanPair{}, err
	}
	got, ok := b.leanAt(want.Toolchain, want.Commit)
	for _, revision := range []string{want.Revision, want.Commit} {
		if ok {
			break
		}
		dir, err := b.EnsureLean(ctx, want.Toolchain, revision)
		if err != nil {
			return LeanPair{}, err
		}
		if got, err = b.LeanPairAt(dir); err != nil {
			return LeanPair{}, err
		}
		ok = got.Commit == want.Commit
	}
	if !ok {
		return LeanPair{}, fmt.Errorf("Mathlib installed at %s, not the recorded %s", got.Commit, want.Commit)
	}
	if !got.Checks() {
		return LeanPair{}, errors.New("this machine's Lean can't recheck proofs: it is older than v4.35.0, or was installed before Lykeion checked where its Mathlib comes from")
	}
	got.Revision = want.Revision
	return got, nil
}

// Project is the Lake project that builds the library lib against the pair.
func (p LeanPair) Project(lib string) (map[string]string, error) {
	manifest, err := leanStudyManifest(p.Dir)
	if err != nil {
		return nil, err
	}
	// JSON string quoting is also valid for these TOML basic string values.
	path, _ := json.Marshal(filepath.Join(p.Dir, "mathlib"))
	return map[string]string{
		"lakefile.toml":      "name = \"study\"\ndefaultTargets = [\"" + lib + "\"]\n\n[[lean_lib]]\nname = \"" + lib + "\"\n\n[[require]]\nname = \"mathlib\"\npath = " + string(path) + "\n",
		"lean-toolchain":     p.Toolchain + "\n",
		"lake-manifest.json": string(manifest),
	}, nil
}

// Env is what a command needs to run the pair's Lean.
func (p LeanPair) Env() []string {
	home := filepath.Join(p.Dir, "elan")
	return []string{"ELAN_HOME=" + home, "ELAN_TOOLCHAIN=" + p.Toolchain,
		"PATH=" + filepath.Join(home, "bin") + ":/usr/bin:/bin:/usr/sbin:/sbin"}
}
