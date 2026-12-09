package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	pytestWheel = "sha256:2c5efc453d45394fdd706ade797c0a81091eccd1d6e4bccfcd476e2b8e0ab5d9"
	pytestSdist = "sha256:b86ada508af81d19edeb213c681b1d48246c1a91d304c6c81a427674c17eb91c"
)

func testOverrides(files []fileOverride, repl map[string]string) overrides {
	fsys := fstest.MapFS{}
	for p, b := range repl {
		fsys["files/"+p] = &fstest.MapFile{Data: []byte(b)}
	}
	return overrides{
		Pins: []pin{
			{Package: "pytest", Version: "9.0.3", Hashes: []string{pytestWheel, pytestSdist}, Reason: "t"},
			{Package: "pillow", Version: "13.0.0", Reason: "t"},
			{Package: "torch", Version: "2.13.0", Reason: "t"},
			{Package: "torchvision", Version: "0.28.0", Bundles: []string{"protein-fold"}, Reason: "t"},
			{Package: "huggingface-hub", Version: "1.33.0", Bundles: []string{"another-bundle"}, Reason: "t"},
			{Package: "serde_json", Version: "1.0.157", Checksum: strings.Repeat("c", 64), Reason: "t"},
		},
		Files: files,
		fsys:  fsys,
	}
}

func bundleFile(t *testing.T, dst, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dst, "protein-fold", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const cargoLock = `[[package]]
name = "serde"
version = "1.0.200"
source = "registry+https://github.com/rust-lang/crates.io-index"
checksum = "` + "aaaaaaaa" + `"

[[package]]
name = "serde_json"
version = "1.0.149"
source = "registry+https://github.com/rust-lang/crates.io-index"
checksum = "` + "bbbbbbbb" + `"
`

func TestSyncKeepsThePinsRaised(t *testing.T) {
	src := fixture(t, map[string]string{
		"environment/Dockerfile":        "FROM python:3.11\nRUN pip install pytest==8.4.1 \\\n    Pillow == 10.3.0 \"torch==2.5.1+cpu\" torchvision==0.19.1 huggingface-hub==0.25.0 pytest-json-ctrf==0.3.5\n",
		"environment/requirements.txt":  "pillow[extra]==12.3.0\ntorch==2.14.0\nnumpy==1.26.4\n",
		"environment/constraints.txt":   "Pillow==11.3.0\n",
		"tests/Dockerfile":              "RUN pip install pytest==8.4.1\n",
		"tests/test.sh":                 "uv run --with pytest==8.4.1 pytest\n",
		"environment/requirements.lock": "numpy==1.26.4 \\\n    --hash=sha256:aaa\npytest==8.4.1 \\\n    --hash=sha256:bbb\npluggy==1.6.0 \\\n    --hash=sha256:ccc\n",
		"tests/requirements-inline.txt": "pytest==8.4.1 --hash=sha256:bbb\n",
		"solution/q/Cargo.lock":         cargoLock,
	})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil)); err != nil {
		t.Fatal(err)
	}
	checks := map[string][]string{
		"task/environment/Dockerfile": {
			"pytest==9.0.3 ", "Pillow == 13.0.0", `"torch==2.13.0+cpu"`, "torchvision==0.28.0", // torchvision is scoped to this bundle
			"huggingface-hub==0.25.0", // its pin is scoped to another bundle
			"pytest-json-ctrf==0.3.5", // a longer name must not match the pytest pin
		},
		"task/environment/requirements.txt": {"pillow[extra]==13.0.0", "torch==2.14.0", "numpy==1.26.4"}, // a newer upstream pin stays
		"task/environment/constraints.txt":  {"Pillow==13.0.0"},
		"task/tests/Dockerfile":             {"pytest==9.0.3"},
		"task/tests/test.sh":                {"--with pytest==9.0.3"},
		"task/solution/q/Cargo.lock":        {`version = "1.0.157"`, `checksum = "` + strings.Repeat("c", 64) + `"`, `version = "1.0.200"`, `checksum = "aaaaaaaa"`},
	}
	for rel, wants := range checks {
		got := bundleFile(t, dst, rel)
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s lacks %q:\n%s", rel, w, got)
			}
		}
		if strings.Contains(got, "8.4.1") && !strings.Contains(got, "ctrf") || strings.Contains(got, "10.3.0") || strings.Contains(got, "bbbbbbbb") {
			t.Errorf("%s kept an old pin:\n%s", rel, got)
		}
	}
	lock := bundleFile(t, dst, "task/environment/requirements.lock")
	want := "numpy==1.26.4 \\\n    --hash=sha256:aaa\npytest==9.0.3 \\\n    --hash=" + pytestWheel + " \\\n    --hash=" + pytestSdist + "\npluggy==1.6.0 \\\n    --hash=sha256:ccc\n"
	if lock != want {
		t.Errorf("hash-locked file = %q, want %q", lock, want)
	}
	inline := bundleFile(t, dst, "task/tests/requirements-inline.txt")
	if want := "pytest==9.0.3 --hash=" + pytestWheel + " --hash=" + pytestSdist + "\n"; inline != want {
		t.Errorf("inline hash line = %q, want %q", inline, want)
	}
	for _, rel := range []string{"environment/Dockerfile", "environment/requirements.txt", "environment/constraints.txt", "environment/requirements.lock", "solution/q/Cargo.lock"} {
		if a, b := bundleFile(t, dst, "task/"+rel), bundleFile(t, dst, "skill/references/"+rel); a != b {
			t.Errorf("task and skill copies of %s differ:\n%s\n---\n%s", rel, a, b)
		}
	}
}

func TestSyncSizesInTheIndexMatchTheBundledFiles(t *testing.T) {
	src := fixture(t, map[string]string{"environment/Dockerfile": "RUN pip install torch==2.5.1 pillow==10.0.0\n", "tests/Dockerfile": "RUN pip install pytest==8.4.1\n"})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil)); err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Workflows []struct {
			Files []struct {
				Path     string
				Size     int64
				Embedded bool
			}
		}
	}
	b, _ := os.ReadFile(filepath.Join(dst, "index.json"))
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	for _, f := range idx.Workflows[0].Files {
		if !f.Embedded || f.Path == "task.toml" { // task.toml loses its contacts and keeps the upstream size
			continue
		}
		if got := int64(len(bundleFile(t, dst, "task/"+f.Path))); got != f.Size {
			t.Errorf("%s: index says %d bytes, the bundle holds %d", f.Path, f.Size, got)
		}
	}
}

func TestSyncDoesNotLowerAPin(t *testing.T) {
	src := fixture(t, map[string]string{"environment/requirements.txt": "pillow==13.0.0\ntorch==2.13.0+cpu\npytest==9.1.0\n"})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil)); err != nil {
		t.Fatal(err)
	}
	if got := bundleFile(t, dst, "task/environment/requirements.txt"); got != "pillow==13.0.0\ntorch==2.13.0+cpu\npytest==9.1.0\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSyncRefusesAHashLockedPinWithoutHashes(t *testing.T) {
	src := fixture(t, map[string]string{"environment/requirements.lock": "pillow==10.0.0 \\\n    --hash=sha256:aaa\n"})
	dst := filepath.Join(t.TempDir(), "bundle")
	err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil))
	if err == nil || !strings.Contains(err.Error(), "hash-locked") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Fatal("bundle written")
	}
}

func sha(s string) string {
	b := sha256.Sum256([]byte(s))
	return hex.EncodeToString(b[:])
}

func TestSyncReplacesAFileAndStopsWhenUpstreamMovesOn(t *testing.T) {
	src := fixture(t, map[string]string{"solution/helpers.py": "import old\n", "environment/Dockerfile": "RUN pip install pillow==10.0.0\n"})
	ov := testOverrides([]fileOverride{{Bundle: "protein-fold", Path: "solution/helpers.py", UpstreamSHA256: sha("import old\n"), Replacement: "protein-fold/helpers.py", Reason: "t"}},
		map[string]string{"protein-fold/helpers.py": "import new  # pillow==10.0.0\n"})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, ov); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"task", "skill/references"} {
		if got := bundleFile(t, dst, root+"/solution/helpers.py"); got != "import new  # pillow==13.0.0\n" {
			t.Errorf("%s helpers.py = %q", root, got)
		}
	}

	put(t, src, "tasks/life-sciences/biology/protein-fold/solution/helpers.py", "import newer_upstream\n")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "upstream moved")
	git(t, src, "tag", "-f", "v0.1.0")
	dst2 := filepath.Join(t.TempDir(), "bundle")
	err := runWith(src, "v0.1.0", dst2, &bytes.Buffer{}, ov)
	if err == nil || !strings.Contains(err.Error(), "changed upstream") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dst2); err == nil {
		t.Fatal("bundle written")
	}
}

func TestBelowFloorFlagsPinsAndHonoursExceptions(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a/task/environment/Dockerfile", "RUN pip install pillow==12.0.0 torch==2.14.0 pytest==8.4.1\n")
	put(t, root, "a/skill/references/environment/Dockerfile", "RUN pip install pillow==12.0.0\n")
	put(t, root, "b/task/environment/Dockerfile", "RUN pip install pillow==12.0.0 torchvision==0.19.1\n")
	put(t, root, "b/task/solution/Cargo.lock", cargoLock)
	put(t, root, "index.json", `{"pillow==1.0":1}`)
	ov := testOverrides(nil, nil)
	ov.Exceptions = []exception{{Bundle: "b", Package: "Pillow", Reason: "t"}}
	got, err := ov.belowFloor(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"a/skill/references/environment/Dockerfile: pillow==12.0.0 is below 13.0.0",
		"a/task/environment/Dockerfile: pillow==12.0.0 is below 13.0.0",
		"a/task/environment/Dockerfile: pytest==8.4.1 is below 9.0.3",
		"b/task/solution/Cargo.lock: serde_json 1.0.149 is below 1.0.157",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"8.4.1", "9.0.3", -1}, {"2.5.1+cpu", "2.13.0", -1}, {"2.13.0+cpu", "2.13.0", 0}, {"26.2", "26.2.0", 0}, {"1.0.157", "1.0.149", 1}, {"0.9.9", "0.10.0", -1}, {"2.10.0", "2.9.9", 1}} {
		got := compareVersions(c.a, c.b)
		if (got < 0) != (c.want < 0) || (got > 0) != (c.want > 0) {
			t.Errorf("compareVersions(%q, %q) = %d, want sign %d", c.a, c.b, got, c.want)
		}
	}
}

// The tests below read the committed bundle, so a bundle that drops below a
// floor, or whose two copies of a file drift apart, fails CI whether or not a
// sync produced it.

const committedBundle = "../../internal/workflow/bundle"

func TestTheCommittedBundleIsAtOrAboveEveryPinFloor(t *testing.T) {
	ov, err := loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	below, err := ov.belowFloor(committedBundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(below) > 0 {
		t.Fatalf("pins below their floor in overrides/pins.json (raise them, or list an exception with a reason):\n  %s", strings.Join(below, "\n  "))
	}
}

func TestEveryOverrideIsAppliedToTheCommittedBundle(t *testing.T) {
	ov, err := loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Pins) == 0 {
		t.Fatal("no pins")
	}
	for _, f := range ov.Files {
		want, err := fs.ReadFile(ov.fsys, "files/"+f.Replacement)
		if err != nil {
			t.Fatal(err)
		}
		for _, root := range []string{"task", "skill/references"} {
			got, err := os.ReadFile(filepath.Join(committedBundle, f.Bundle, filepath.FromSlash(root), filepath.FromSlash(f.Path)))
			if root == "skill/references" && os.IsNotExist(err) {
				continue // only environment files are mirrored as references
			}
			if err != nil {
				t.Fatal(err)
			}
			// The replacement itself goes through the pin floors.
			wantPinned, err := ov.raisePins(f.Bundle, f.Path, want)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, wantPinned) {
				t.Errorf("%s/%s/%s is not the override in overrides/files/%s", f.Bundle, root, f.Path, f.Replacement)
			}
		}
	}
	for _, e := range ov.Exceptions {
		if e.Reason == "" {
			t.Errorf("exception %+v has no reason", e)
		}
	}
}

func TestTheCommittedBundleKeepsTaskAndSkillCopiesIdentical(t *testing.T) {
	slugs, err := os.ReadDir(committedBundle)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, s := range slugs {
		if !s.IsDir() {
			continue
		}
		refs := filepath.Join(committedBundle, s.Name(), "skill", "references")
		filepath.WalkDir(refs, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(refs, p)
			mine, _ := os.ReadFile(p)
			theirs, err := os.ReadFile(filepath.Join(committedBundle, s.Name(), "task", rel))
			if err != nil || !bytes.Equal(mine, theirs) {
				t.Errorf("%s/skill/references/%s differs from task/%s", s.Name(), filepath.ToSlash(rel), filepath.ToSlash(rel))
			}
			checked++
			return nil
		})
	}
	if checked < 100 {
		t.Fatalf("only %d reference files compared", checked)
	}
}
