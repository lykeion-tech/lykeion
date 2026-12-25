package envs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"lykeion/server/internal/records"
)

var leanToolchainPattern = regexp.MustCompile(`^leanprover/lean4:v[0-9A-Za-z.\-]+$`)

// leanReleased starts the folder name of a pair whose Mathlib commit was
// checked before any of its code ran. Earlier versions installed pairs without
// it: they still run Lean, but never check a proof.
const leanReleased = "released-"

func leanPair(toolchain, mathlib string) (string, error) {
	if !leanToolchainPattern.MatchString(toolchain) {
		return "", errors.New("lean must be a leanprover/lean4 version tag")
	}
	if mathlib == "" {
		_, mathlib, _ = strings.Cut(toolchain, ":")
	}
	if !records.MathlibRevision.MatchString(mathlib) {
		return "", errors.New("mathlib must be a version tag or a 7 to 40 character hexadecimal revision")
	}
	return strings.NewReplacer("/", "-", ":", "-").Replace(toolchain) + "@" + mathlib, nil
}

// EnsureLeanRoot reserves a trusted read-only root before a run's sandbox
// starts, so a newly built pair is visible to that already-running agent.
func (b *Bases) EnsureLeanRoot() error {
	root := filepath.Join(b.Dir, "lean")
	if err := os.MkdirAll(root, 0755); err != nil {
		return err
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("Lean base folder is not a real directory")
	}
	return nil
}

// EnsureLean installs a toolchain and Mathlib pair once, in its own capped
// volume. Without a volume to cap the install, only a ready pair is used.
func (b *Bases) EnsureLean(ctx context.Context, toolchain, mathlib string) (string, error) {
	older, err := leanPair(toolchain, mathlib)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	slug := leanReleased + older
	dir := filepath.Join(b.Dir, "lean", slug)
	if ready, err := b.leanReady(slug, dir); ready || err != nil {
		return dir, err
	}
	// A full commit may already be installed under its tag.
	if p, ok := b.leanAt(toolchain, mathlib); ok {
		return p.Dir, nil
	}
	if b.vol == nil || !records.LeanChecks(toolchain) {
		dir := filepath.Join(b.Dir, "lean", older)
		if ready, err := b.leanReady(older, dir); ready || err != nil {
			return dir, err
		}
	}
	if b.vol == nil {
		return "", fmt.Errorf("Lean environment: %w", b.unavailable())
	}
	ctx, cancel := context.WithTimeout(ctx, setupLimit)
	defer cancel()
	l := b.lock("lean:" + slug)
	for !l.TryLock() {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer l.Unlock()
	if err := b.EnsureLeanRoot(); err != nil {
		return "", err
	}
	if ready, err := b.leanReady(slug, dir); ready || err != nil {
		return dir, err
	}
	// Other daemons on this machine share the folder.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	release, err := projectFileLease(ctx, b.Dir, dir)
	if err != nil {
		return "", err
	}
	defer release()
	if ready, err := b.leanReady(slug, dir); ready || err != nil {
		return dir, err
	}
	_, rev, _ := strings.Cut(slug, "@")
	err = b.provision(ctx, "lean-"+slug, dir, filepath.Join(dir, "ready"), baseSizes["lean"], func(ctx context.Context) error {
		if err := b.buildLean(ctx, dir, toolchain, rev); err != nil {
			return fmt.Errorf("building the Lean base: %w", err)
		}
		return nil
	})
	if err != nil {
		// A command stopped at the limit says only that it was killed.
		return "", errors.Join(err, ctx.Err())
	}
	return dir, nil
}

// abandonedInstall is how old an unfinished install's image must be to be
// removed. Versions that take no lease end an install after setupLimit; the
// rest allows for a machine that slept meanwhile.
const abandonedInstall = 24 * time.Hour

// SweepLean removes the images of Lean installs that a crash cut short, never
// one that a daemon on this machine may still be installing.
func (b *Bases) SweepLean(ctx context.Context) {
	if b.vol == nil {
		return
	}
	entries, _ := os.ReadDir(b.images()) // no folder yet means no installs
	for _, e := range entries {
		slug, building := strings.CutSuffix(e.Name(), ".building"+b.vol.ext())
		slug, lean := strings.CutPrefix(slug, "lean-")
		info, err := e.Info()
		if !building || !lean || !strings.HasPrefix(strings.TrimPrefix(slug, leanReleased), "leanprover-lean4-") ||
			err != nil || info.Mode()&os.ModeSymlink != 0 || time.Since(info.ModTime()) < abandonedInstall {
			continue
		}
		if err := b.removeAbandoned(ctx, slug, filepath.Join(b.images(), e.Name())); err != nil {
			slog.Warn("an unfinished Lean install was left", "image", e.Name(), "err", err)
		}
	}
}

func (b *Bases) removeAbandoned(ctx context.Context, slug, image string) error {
	l := b.lock("lean:" + slug)
	if !l.TryLock() {
		return nil
	}
	defer l.Unlock()
	dir := filepath.Join(b.Dir, "lean", slug)
	try, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	release, err := projectFileLease(try, b.Dir, dir)
	if err != nil {
		return err
	}
	defer release()
	// Where a sealed image exists it is the one mounted, and may be in use.
	if _, err := os.Lstat(b.sealedImage("lean-" + slug)); errors.Is(err, os.ErrNotExist) && b.vol.mounted(dir) {
		// Not forced: this fails while anything still uses the volume.
		if err := b.vol.detach(ctx, dir); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(image)
}

// leanReady reports a ready pair, mounting its sealed volume when needed.
func (b *Bases) leanReady(slug, dir string) (bool, error) {
	b.attachSealed("lean-"+slug, dir)
	for _, path := range []string{filepath.Join(b.Dir, "lean"), dir} {
		fi, e := os.Lstat(path)
		if os.IsNotExist(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return false, errors.New("Lean pair folder is not a real directory")
		}
	}
	fi, e := os.Lstat(filepath.Join(dir, "ready"))
	if e == nil && fi.Mode().IsRegular() {
		return true, nil
	}
	if e != nil && !os.IsNotExist(e) {
		return false, e
	}
	return false, nil
}

func (b *Bases) checkedLean(dir string) (string, error) {
	root := filepath.Join(b.Dir, "lean")
	if filepath.Dir(dir) != root {
		return "", errors.New("Lean pair is outside the trusted base folder")
	}
	name := filepath.Base(dir)
	older := strings.TrimPrefix(name, leanReleased)
	tag, rev, ok := strings.Cut(strings.TrimPrefix(older, "leanprover-lean4-"), "@")
	toolchain := "leanprover/lean4:" + tag
	slug, err := leanPair(toolchain, rev)
	if err != nil || !ok || slug != older {
		return "", errors.New("invalid Lean pair")
	}
	b.attachSealed("lean-"+name, dir)
	for _, p := range []string{root, dir} {
		fi, e := os.Lstat(p)
		if e != nil {
			return "", e
		}
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("Lean base folder is not a real directory")
		}
	}
	fi, err := os.Lstat(filepath.Join(dir, "ready"))
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("Lean pair is not ready")
	}
	return toolchain, nil
}

func (s *Study) selectedLean() string    { s.leanMu.Lock(); defer s.leanMu.Unlock(); return s.leanDir }
func (s *Study) rememberLean(dir string) { s.leanMu.Lock(); defer s.leanMu.Unlock(); s.leanDir = dir }

// loadLean reads the study's selection only in its sandbox; a link planted
// by an agent cannot make the daemon read a private file.
func (s *Study) loadLean(ctx context.Context) error {
	out, err := s.Run(ctx, nil, s.Dir, "/bin/sh", "-c", `[ -e lean/.lyk-pair ] || exit 0; head -c 1025 lean/.lyk-pair`)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		s.rememberLean("")
		return nil
	}
	slug := string(out)
	if len(out) > 1024 || strings.ContainsAny(slug, "/\\\n\r\x00") {
		return errors.New("invalid Lean pair")
	}
	dir := filepath.Join(s.Bases.Dir, "lean", slug)
	if _, err := s.Bases.checkedLean(dir); err != nil {
		return err
	}
	s.rememberLean(dir)
	return nil
}

// UseLean only writes study-owned files through the sandbox. The manifest
// points every package at the trusted shared tree, leaving proofs and the
// root project's build products in the study.
func (s *Study) UseLean(ctx context.Context, dir string) error {
	if s.Run == nil {
		return errNoRunner
	}
	toolchain, err := s.Bases.checkedLean(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, setupLimit)
	defer cancel()
	unlock, err := s.studyLock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	files, err := LeanPair{Dir: dir, Toolchain: toolchain}.Project("Study")
	if err != nil {
		return err
	}
	_, err = s.Run(ctx, nil, s.Dir, "/bin/sh", "-c", `set -eu
mkdir -p lean
printf '%s' "$1" > lean/lakefile.toml
printf '%s' "$2" > lean/lean-toolchain
printf '%s' "$3" > lean/lake-manifest.json
printf '%s' "$4" > lean/.lyk-pair`, "sh", files["lakefile.toml"], files["lean-toolchain"], files["lake-manifest.json"], filepath.Base(dir))
	if err == nil {
		s.rememberLean(dir)
	}
	return err
}

func leanStudyManifest(dir string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, "mathlib", "lake-manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	var packages []map[string]any
	if err := json.Unmarshal(manifest["packages"], &packages); err != nil {
		return nil, err
	}
	for _, p := range packages {
		name, ok := p["name"].(string)
		if !ok || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
			return nil, errors.New("invalid Mathlib package name")
		}
		p["type"], p["dir"], p["inherited"] = "path", filepath.Join(dir, "mathlib", ".lake", "packages", name), true
		for _, key := range []string{"url", "rev", "inputRev", "subDir"} {
			delete(p, key)
		}
	}
	packages = append(packages, map[string]any{"name": "mathlib", "scope": "", "type": "path", "dir": filepath.Join(dir, "mathlib"), "inherited": false, "configFile": "lakefile.lean", "manifestFile": "lake-manifest.json"})
	return json.Marshal(map[string]any{"version": "1.2.0", "name": "study", "lakeDir": ".lake", "packagesDir": ".lake/packages", "packages": packages, "fixedToolchain": true})
}
