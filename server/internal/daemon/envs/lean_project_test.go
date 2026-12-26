package envs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkLean = "leanprover/lean4:v4.35.0"

func TestLeanVersionFloor(t *testing.T) {
	for tag, want := range map[string]bool{"v4.34.9": false, "v4.35.0-rc1": false, "v4.35.0": true, "v4.36.0-rc1": true, "v5.0.0": true, "nightly": false} {
		if got := (LeanPair{Dir: "/lean/released-x", Toolchain: "leanprover/lean4:" + tag}).Checks(); got != want {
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
	if err != nil || got.Commit != commit || got.Dir != filepath.Join(b.Dir, "lean", "released-leanprover-lean4-v4.35.0@"+commit) {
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
			if err := os.Mkdir(filepath.Join(b.Dir, "lean", "released-leanprover-lean4-v4.35.0@0000000"), 0o755); err != nil {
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

// olderLeanPair is a pair installed before Mathlib's commit was checked.
func olderLeanPair(t *testing.T, b *Bases, tag string) string {
	t.Helper()
	dir := filepath.Join(b.Dir, "lean", "leanprover-lean4-"+tag+"@"+tag)
	for name, content := range map[string]string{"ready": "", "mathlib/.git/HEAD": strings.Repeat("a", 40) + "\n", "mathlib/lake-manifest.json": `{"packages":[]}`} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestAnOlderLeanPairNeverChecks(t *testing.T) {
	b, f := fakeLeanBases(t)
	ctx := t.Context()
	older := olderLeanPair(t, b, "v4.35.0")
	// A study that selected it keeps its Lean, without checks.
	s := newStudy(b, t.TempDir())
	if err := s.UseLean(ctx, older); err != nil {
		t.Fatal(err)
	}
	p, ok, err := newStudy(b, s.Dir).LeanPair()
	if err != nil || !ok || p.Dir != older || p.Checks() {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	want := LeanPair{Toolchain: checkLean, Revision: "v4.35.0", Commit: strings.Repeat("a", 40)}
	vol := b.vol
	b.vol = nil
	if dir, err := b.EnsureLean(ctx, checkLean, ""); err != nil || dir != older {
		t.Fatal(dir, err)
	}
	if got, err := b.EnsureLeanPair(ctx, want); err == nil {
		t.Fatalf("rechecks with %+v", got)
	}
	b.vol = vol
	got, err := b.EnsureLeanPair(ctx, want)
	if err != nil || got.Dir == older || !got.Checks() || f.lakeCalls == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if dir, err := b.EnsureLean(ctx, checkLean, ""); err != nil || dir != got.Dir {
		t.Fatal(dir, err)
	}
	if _, err := os.Stat(filepath.Join(older, "ready")); err != nil {
		t.Fatal(err)
	}
}

func TestALeanTooOldToCheckIsNeverAJudge(t *testing.T) {
	b, f := fakeLeanBases(t)
	olderLeanPair(t, b, "v4.30.0")
	got, err := b.EnsureLeanPair(t.Context(), LeanPair{Toolchain: testLean, Revision: "v4.30.0", Commit: strings.Repeat("a", 40)})
	if err == nil || len(f.calls) != 0 {
		t.Fatalf("rechecks with %+v: %v %v", got, err, f.calls)
	}
}

func TestAnOlderLeanPairThatCouldNeverCheckIsReused(t *testing.T) {
	b, f := fakeLeanBases(t)
	older := olderLeanPair(t, b, "v4.30.0")
	for _, revision := range []string{"", strings.Repeat("a", 40)} {
		if dir, err := b.EnsureLean(t.Context(), testLean, revision); err != nil || dir != older || len(f.calls) != 0 {
			t.Fatal(dir, err, f.calls)
		}
	}
}

func TestSweepRemovesOnlyAbandonedLeanInstalls(t *testing.T) {
	b, _ := fakeLeanBases(t)
	ctx := t.Context()
	v := b.vol.(*fakeVolume)
	image := func(name string, age time.Duration) string {
		t.Helper()
		path := filepath.Join(b.images(), name)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	pair := func(tag string) string {
		t.Helper()
		dir := filepath.Join(b.Dir, "lean", "released-leanprover-lean4-"+tag+"@"+tag)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	const day = 25 * time.Hour
	building := func(tag string) string { return "lean-" + filepath.Base(pair(tag)) + ".building.img" }

	gone := []string{image(building("v4.35.0"), day), image(strings.Replace(building("v4.35.0"), "released-", "", 1), day)}
	pair("v4.35.0")
	if err := os.MkdirAll(filepath.Join(b.Dir, "lean", "leanprover-lean4-v4.35.0@v4.35.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Still mounted, as a crash without a restart leaves it.
	mounted := image(building("v4.36.0"), day)
	if err := v.attach(ctx, mounted, pair("v4.36.0"), false); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(mounted, 0o755); err != nil { // the fake moved it
		t.Fatal(err)
	}
	old := time.Now().Add(-day)
	os.Chtimes(mounted, old, old)

	kept := []string{image(building("v4.37.0"), time.Minute), image("python.building.img", day), image("lean-notes.building.img", day),
		image("lean-released-leanprover-lean4-v4.37.0@v4.37.0.img", day)}
	// Another daemon is installing it.
	leased := image(building("v4.38.0"), day)
	release, err := projectFileLease(ctx, b.Dir, pair("v4.38.0"))
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(b.images(), building("v4.39.0"))
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	kept = append(kept, leased, link, outside)

	b.SweepLean(ctx)
	for _, path := range append(gone, mounted) {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", filepath.Base(path), err)
		}
	}
	if v.mounted(pair("v4.36.0")) {
		t.Error("an abandoned install stays mounted")
	}
	for _, path := range kept {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("removed: %v", err)
		}
	}
	release()
	b.SweepLean(ctx)
	if _, err := os.Lstat(leased); !os.IsNotExist(err) {
		t.Error("the finished install's image is left", err)
	}
}

func TestSweepLeavesAnInstallsBusyVolume(t *testing.T) {
	b, _ := fakeLeanBases(t)
	v := b.vol.(*fakeVolume)
	v.busy = true
	if _, err := b.buildLeanForTest(t.Context(), checkLean, ""); err == nil {
		t.Fatal("published a volume in use")
	}
	image := filepath.Join(b.images(), "lean-released-leanprover-lean4-v4.35.0@v4.35.0.building.img")
	if err := os.Mkdir(image, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(image, old, old)
	b.SweepLean(t.Context())
	if _, err := os.Lstat(image); err != nil {
		t.Fatal("removed the image of a volume in use:", err)
	}
}

func TestTwoDaemonsInstallALeanPairOnce(t *testing.T) {
	b, f := fakeLeanBases(t)
	dir := filepath.Join(b.Dir, "lean", "released-leanprover-lean4-v4.35.0@v4.35.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	release, err := projectFileLease(t.Context(), b.Dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := b.EnsureLean(ctx, checkLean, ""); err == nil || len(f.calls) != 0 {
		t.Fatalf("installed beside another daemon: %v %v", err, f.calls)
	}
	release()
	if _, err := b.EnsureLean(t.Context(), checkLean, ""); err != nil {
		t.Fatal(err)
	}
}

func TestReadyLeanPairs(t *testing.T) {
	b, _ := fakeLeanBases(t)
	if got := b.readLeanPairs(); len(got) != 0 {
		t.Fatalf("no folder yet: %+v", got)
	}
	ctx := context.Background()
	for _, v := range []string{"v4.34.0", "v4.35.0"} {
		if _, err := b.buildLeanForTest(ctx, "leanprover/lean4:"+v, v); err != nil {
			t.Fatal(err)
		}
	}
	// An unfinished folder and a pair from before Mathlib's commit was checked.
	if err := os.MkdirAll(filepath.Join(b.Dir, "lean", "released-leanprover-lean4-v4.36.0@v4.36.0"), 0755); err != nil {
		t.Fatal(err)
	}
	// A mount that hangs never holds the caller, which hears of the pair once it is read.
	vol := b.vol.(*fakeVolume)
	if err := vol.detach(ctx, filepath.Join(b.Dir, "lean", "released-leanprover-lean4-v4.35.0@v4.35.0")); err != nil {
		t.Fatal(err)
	}
	vol.mu.Lock()
	asked := make(chan []LeanPair, 1)
	go func() { asked <- b.ReadyLeanPairs() }()
	select {
	case got := <-asked:
		if len(got) != 0 {
			t.Errorf("before they were read: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("waited for a mount")
	}
	vol.mu.Unlock()
	var got []LeanPair
	for deadline := time.Now().Add(5 * time.Second); len(got) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got = b.ReadyLeanPairs()
	}
	if len(got) != 1 || got[0].Toolchain != checkLean || got[0].Revision != "v4.35.0" || got[0].Commit != strings.Repeat("a", 40) {
		t.Fatalf("%+v", got)
	}
}
