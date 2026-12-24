package envs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const checkLean = "leanprover/lean4:v4.35.0"

func TestLeanVersionFloor(t *testing.T) {
	for tag, want := range map[string]bool{"v4.34.9": false, "v4.35.0-rc1": false, "v4.35.0": true, "v4.36.0-rc1": true, "v5.0.0": true, "nightly": false} {
		if got := (LeanPair{Toolchain: "leanprover/lean4:" + tag}).Checks(); got != want {
			t.Errorf("%s: %v", tag, got)
		}
	}
}

func TestLeanPackagesRoundTrip(t *testing.T) {
	commit := strings.Repeat("c", 40)
	p := LeanPair{Dir: "/somewhere", Toolchain: checkLean, Revision: "v4.35.0", Commit: commit}
	want := "# lean base\nleanprover/lean4:v4.35.0\nv4.35.0\n" + commit + "\n\n# lean study\n\n"
	if p.Packages() != want {
		t.Fatalf("%q", p.Packages())
	}
	got, err := ParseLeanPackages(p.Packages())
	p.Dir = ""
	if err != nil || got != p {
		t.Fatalf("%+v %v", got, err)
	}
	for _, list := range []string{
		"# python base\nnumpy\n\n# python study\n",
		strings.Replace(want, commit, commit[1:], 1),
		strings.Replace(want, checkLean, "leanprover/lean4:v4;rm", 1),
		strings.Replace(want, "\nv4.35.0\n", "\nmain\n", 1),
		strings.Replace(want, "\nv4.35.0\n", "\n\n", 1),
		want + "extra",
	} {
		if _, err := ParseLeanPackages(list); err == nil {
			t.Errorf("accepted %q", list)
		}
	}
}

func TestEnsureLeanPairReusesTheRevisionItWasInstalledUnder(t *testing.T) {
	b, f := fakeLeanBases(t)
	ctx := context.Background()
	dir, err := b.buildLeanForTest(ctx, checkLean, "v4.35.0")
	if err != nil {
		t.Fatal(err)
	}
	want := LeanPair{Toolchain: checkLean, Revision: "v4.35.0", Commit: strings.Repeat("a", 40)}
	git, lake := f.gitCalls, f.lakeCalls
	got, err := b.EnsureLeanPair(ctx, want)
	want.Dir = dir
	if err != nil || got != want || f.gitCalls != git || f.lakeCalls != lake {
		t.Fatalf("%+v %v git %d→%d lake %d→%d", got, err, git, f.gitCalls, lake, f.lakeCalls)
	}
}

func TestEnsureLeanPairNeverSubstitutes(t *testing.T) {
	b, f := fakeLeanBases(t)
	ctx := context.Background()
	if _, err := b.buildLeanForTest(ctx, checkLean, "v4.35.0"); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("c", 40)
	want := LeanPair{Toolchain: checkLean, Revision: "v4.35.0", Commit: commit}
	got, err := b.EnsureLeanPair(ctx, want)
	if err == nil && got.Packages() != want.Packages() {
		t.Fatalf("recorded list changed: %q", got.Packages())
	}
	if err != nil || got.Commit != commit || got.Dir != filepath.Join(b.Dir, "lean", "leanprover-lean4-v4.35.0@"+commit) {
		t.Fatalf("%+v %v", got, err)
	}
	f.moved = true
	if got, err := b.EnsureLeanPair(ctx, LeanPair{Toolchain: checkLean, Revision: "v4.35.0", Commit: strings.Repeat("d", 40)}); err == nil {
		t.Fatalf("substituted %+v", got)
	}
}

func TestAReadyLeanPairIsFoundByItsCommit(t *testing.T) {
	commit := strings.Repeat("a", 40) // what the fake's tags check out to
	for _, installed := range []string{"v4.35.0", commit} {
		t.Run(installed, func(t *testing.T) {
			b, f := fakeLeanBases(t)
			ctx := context.Background()
			dir, err := b.buildLeanForTest(ctx, checkLean, installed)
			if err != nil {
				t.Fatal(err)
			}
			// A folder that is not a ready pair is passed over, and a sealed
			// one is mounted again after a restart.
			if err := os.Mkdir(filepath.Join(b.Dir, "lean", "leanprover-lean4-v4.35.0@0000000"), 0o755); err != nil {
				t.Fatal(err)
			}
			b.vol.(*fakeVolume).forget()
			calls, git := len(f.calls), f.gitCalls
			// Another tag name for the same commit.
			want := LeanPair{Toolchain: checkLean, Revision: "v4.35.1", Commit: commit}
			got, err := b.EnsureLeanPair(ctx, want)
			if err != nil || got.Dir != dir || got.Packages() != want.Packages() {
				t.Fatalf("%+v %v", got, err)
			}
			if same, err := b.EnsureLean(ctx, checkLean, commit); err != nil || same != dir {
				t.Fatal(same, err)
			}
			if len(f.calls) != calls || f.gitCalls != git {
				t.Fatal("installed again:", f.calls[calls:])
			}
		})
	}
}

func TestLeanProjectNamesItsLibrary(t *testing.T) {
	b, _ := fakeLeanBases(t)
	dir, err := b.buildLeanForTest(context.Background(), checkLean, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.LeanPairAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.Project("Check")
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	if !strings.Contains(files["lakefile.toml"], `defaultTargets = ["Check"]`) || !strings.Contains(files["lakefile.toml"], "[[lean_lib]]\nname = \"Check\"\n") {
		t.Fatal(files["lakefile.toml"])
	}
	if files["lean-toolchain"] != checkLean+"\n" || !strings.Contains(files["lake-manifest.json"], `"version":"1.2.0"`) {
		t.Fatal(files)
	}
	want := []string{"ELAN_HOME=" + filepath.Join(dir, "elan"), "ELAN_TOOLCHAIN=" + checkLean, "PATH=" + filepath.Join(dir, "elan", "bin") + ":/usr/bin:/bin:/usr/sbin:/sbin"}
	if strings.Join(p.Env(), "\n") != strings.Join(want, "\n") {
		t.Fatal(p.Env())
	}
}

func TestStudyLeanPairIsTheSelectedOne(t *testing.T) {
	b, _ := fakeLeanBases(t)
	ctx := context.Background()
	dir, err := b.buildLeanForTest(ctx, checkLean, "")
	if err != nil {
		t.Fatal(err)
	}
	s := newStudy(b, t.TempDir())
	if _, ok, err := s.LeanPair(); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := s.UseLean(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// A later view of the study reads the selection from its folder.
	p, ok, err := newStudy(b, s.Dir).LeanPair()
	if err != nil || !ok || p.Dir != dir || p.Commit != strings.Repeat("a", 40) {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
}

func TestLeanInstallBuildsMathlibAndSealsUncompressed(t *testing.T) {
	b, f := fakeLeanBases(t)
	dir, err := b.buildLeanForTest(context.Background(), checkLean, "")
	if err != nil {
		t.Fatal(err)
	}
	get := index(f.calls, "lake exe cache get")
	if get < 0 || index(f.calls, "lake build Mathlib") != get+1 {
		t.Fatal(f.calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache")); !os.IsNotExist(err) {
		t.Fatal("download cache sealed into the pair", err)
	}
	v := b.vol.(*fakeVolume)
	if !v.sealed["lean-"+filepath.Base(dir)+".img"] || v.size != 16<<30 {
		t.Fatal(v.sealed, v.size)
	}
	if err := b.buildBaseForTest(context.Background(), Python); err != nil {
		t.Fatal(err)
	}
	if uncompressed, ok := v.sealed["python.img"]; !ok || uncompressed {
		t.Fatal(v.sealed)
	}
}
