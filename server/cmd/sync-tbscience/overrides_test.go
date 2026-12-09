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
			{Package: "pillow", Version: "13.0.0", RequiresPython: "3.11", Reason: "t"},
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
	for _, rel := range []string{"environment/Dockerfile", "environment/requirements.txt", "environment/requirements.lock", "solution/q/Cargo.lock"} {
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
	ov := testOverrides([]fileOverride{
		{Bundle: "protein-fold", Path: "solution/helpers.py", UpstreamSHA256: sha("import old\n"), Replacement: "protein-fold/helpers.py", Reason: "t"},
		{Bundle: "protein-fold", Path: "environment/Dockerfile", UpstreamSHA256: sha("RUN pip install pillow==10.0.0\n"), Replacement: "protein-fold/Dockerfile", Reason: "t"},
	}, map[string]string{"protein-fold/helpers.py": "import new\n", "protein-fold/Dockerfile": "FROM python:3.11\nRUN pip install pillow==10.0.0 # new\n"})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, ov); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"task", "skill/references"} {
		if got := bundleFile(t, dst, root+"/solution/helpers.py"); root == "task" && got != "import new\n" {
			t.Errorf("%s helpers.py = %q", root, got)
		}
		if got := bundleFile(t, dst, root+"/environment/Dockerfile"); got != "FROM python:3.11\nRUN pip install pillow==13.0.0 # new\n" {
			t.Errorf("%s Dockerfile = %q: the replacement must still go through the floors", root, got)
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
	}{{"8.4.1", "9.0.3", -1}, {"2.5.1+cpu", "2.13.0", -1}, {"2.13.0+cpu", "2.13.0", 0}, {"26.2", "26.2.0", 0}, {"1.0.157", "1.0.149", 1}, {"0.9.9", "0.10.0", -1}, {"2.10.0", "2.9.9", 1},
		{"13.0.0rc1", "13.0.0", -1}, {"13.0.0rc1", "12.9.9", 1}, {"13.0.0a1", "13.0.0b1", -1}, {"13.0.0b2", "13.0.0rc1", -1}, {"13.0.0rc1", "13.0.0rc2", -1},
		{"13.0.0.dev3", "13.0.0a1", -1}, {"13.0.0.post1", "13.0.0", 1}, {"13.0.0-rc.1", "13.0.0", -1}, {"13.0.0", "13.0.0", 0}} {
		got := compareVersions(c.a, c.b)
		if (got < 0) != (c.want < 0) || (got > 0) != (c.want > 0) {
			t.Errorf("compareVersions(%q, %q) = %d, want sign %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSyncHonoursExceptions(t *testing.T) {
	src := fixture(t, map[string]string{
		"environment/Dockerfile":       "RUN pip install pillow==10.3.0 torch==2.5.1 pytest==8.4.1\n",
		"environment/requirements.txt": "torch==2.5.1\n",
		"tests/requirements.txt":       "torch==2.5.1\n",
		"solution/q/Cargo.lock":        cargoLock,
	})
	ov := testOverrides(nil, nil)
	ov.Exceptions = []exception{
		{Bundle: "protein-fold", Package: "Pillow", Reason: "t"},
		{Bundle: "protein-fold", Package: "serde-json", Reason: "t"},
		{Bundle: "protein-fold", Package: "torch", Path: "tests/*", Reason: "t"},
	}
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, ov); err != nil {
		t.Fatalf("an excepted pin must not fail the sync: %v", err)
	}
	if got := bundleFile(t, dst, "task/environment/Dockerfile"); got != "RUN pip install pillow==10.3.0 torch==2.13.0 pytest==9.0.3\n" {
		t.Errorf("Dockerfile = %q: the pillow exception was not honoured, or torch/pytest were not raised", got)
	}
	if got := bundleFile(t, dst, "task/environment/requirements.txt"); got != "torch==2.13.0\n" {
		t.Errorf("a path-scoped exception leaked into another file: %q", got)
	}
	if got := bundleFile(t, dst, "task/tests/requirements.txt"); got != "torch==2.5.1\n" {
		t.Errorf("the path-scoped exception was not honoured: %q", got)
	}
	if got := bundleFile(t, dst, "task/solution/q/Cargo.lock"); !strings.Contains(got, `version = "1.0.149"`) || strings.Contains(got, "1.0.157") {
		t.Errorf("the crate exception was not honoured:\n%s", got)
	}
}

func TestSyncRaisesRecipeFilesOnly(t *testing.T) {
	src := fixture(t, map[string]string{
		"environment/Dockerfile": "RUN pip install pillow==13.0.0\n",
		"solution/note.md":       "The tests install pytest==8.4.1.\n",
	})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil)); err != nil {
		t.Fatal(err)
	}
	if got := bundleFile(t, dst, "task/solution/note.md"); got != "The tests install pytest==8.4.1.\n" {
		t.Errorf("prose was rewritten: %q", got)
	}

	// Code is not rewritten either, but a floor-breaking pin in it is not
	// let through silently.
	src = fixture(t, map[string]string{"solution/run.py": "subprocess.run(['pip', 'install', 'pillow==10.0.0'])\n"})
	dst = filepath.Join(t.TempDir(), "bundle")
	err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil))
	if err == nil || !strings.Contains(err.Error(), "solution/run.py: pillow==10.0.0 is below 13.0.0") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Fatal("bundle written")
	}
}

func TestIsRecipe(t *testing.T) {
	for rel, want := range map[string]bool{
		"environment/Dockerfile": true, "tests/Dockerfile.gpu": true, "environment/requirements-dev.txt": true,
		"environment/constraints.txt": true, "tests/requirements.lock": true, "solution/Cargo.lock": true,
		"tests/test.sh": true, "solution/pyproject.toml": true,
		"tests/pytest-json-ctrf.requirements.txt": true, "environment/getdist-requirements.txt": true, "tests/test-constraints.txt": true,
		"tests/conda-lock.txt": true, "environment/environment.yml": true, "environment/conda-env.yaml": true, "Pipfile": true, "Pipfile.lock": true,
		"poetry.lock": true, "uv.lock": true, "environment/project/lake-manifest.json": true, "environment/project/lean-toolchain": true,
		"environment/data/HBVhelper/DESCRIPTION": true, "solution/runner/Cargo.toml": true, "environment/setup.py": true,
		"environment/data/spec.json": false, "environment/data/unlocked.csv": false,
		"README.md": false, "solution/run.py": false, "task.toml": false, "tests/test_outputs.py": false,
	} {
		if got := isRecipe(rel); got != want {
			t.Errorf("isRecipe(%q) = %v", rel, got)
		}
	}
}

func TestSyncEmbedsAndRaisesEveryRecipeFile(t *testing.T) {
	src := fixture(t, map[string]string{
		"tests/Dockerfile":                        "COPY constraints.txt /tmp/constraints.txt\nCOPY pytest-json-ctrf.requirements.txt /opt/locks/\nRUN pip install pytest==8.4.1 --constraint /tmp/constraints.txt \\\n    && pip install --require-hashes -r /opt/locks/pytest-json-ctrf.requirements.txt\n",
		"tests/constraints.txt":                   "pytest==8.4.1\n",
		"tests/pytest-json-ctrf.requirements.txt": "pytest==8.4.1 \\\n    --hash=sha256:old\n",
	})
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil)); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{
		"task/tests/constraints.txt":                   "pytest==9.0.3\n",
		"task/tests/pytest-json-ctrf.requirements.txt": "pytest==9.0.3 \\\n    --hash=" + pytestWheel + " \\\n    --hash=" + pytestSdist + "\n",
	} {
		if got := bundleFile(t, dst, rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
}

func TestSyncFailsWhenADockerfileInstallsFromAListedFile(t *testing.T) {
	src := fixture(t, map[string]string{
		"tests/Dockerfile": "COPY deps.pins /tmp/deps.txt\nRUN pip install -r /tmp/deps.txt\n",
		"tests/deps.pins":  "pytest==8.4.1\n",
	})
	dst := filepath.Join(t.TempDir(), "bundle")
	err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil))
	if err == nil || !strings.Contains(err.Error(), "tests/Dockerfile installs from tests/deps.pins, which is not embedded") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Fatal("bundle written")
	}
}

func TestSyncEmbedsACondaLockAndFloorChecksIt(t *testing.T) {
	lock := "@EXPLICIT\nhttps://conda.anaconda.org/conda-forge/noarch/pytest-8.4.1-pyhd8ed1ab_0.conda\n"
	src := fixture(t, map[string]string{
		"tests/Dockerfile":     "FROM condaforge/miniforge3:24.11.3-2\nCOPY conda-lock.txt /tmp/conda-lock.txt\nRUN mamba create -y -n verifier --file /tmp/conda-lock.txt && mamba clean -afy\n",
		"tests/conda-lock.txt": lock,
	})
	dst := filepath.Join(t.TempDir(), "bundle")
	err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil))
	if err == nil || !strings.Contains(err.Error(), "tests/conda-lock.txt: pytest-8.4.1 (conda lock) is below 9.0.3") {
		t.Fatalf("err = %v", err)
	}
	ov := testOverrides(nil, nil)
	ov.Exceptions = []exception{{Bundle: "protein-fold", Package: "pytest", Path: "tests/conda-lock.txt", Reason: "t"}}
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, ov); err != nil {
		t.Fatal(err)
	}
	if got := bundleFile(t, dst, "task/tests/conda-lock.txt"); got != lock {
		t.Errorf("conda-lock.txt = %q", got)
	}
}

func TestBelowFloorReadsCondaEnvironmentFiles(t *testing.T) {
	root := t.TempDir()
	put(t, root, "e/task/environment/environment.yml", "dependencies:\n  - python=3.11\n  - pillow=12.1.1\n  - pytest==9.0.3\n  - pip:\n    - torch==2.5.1\n")
	got, err := testOverrides(nil, nil).belowFloor(root)
	if err != nil {
		t.Fatal(err)
	}
	want := "e/task/environment/environment.yml: pillow=12.1.1 (conda environment) is below 13.0.0\ne/task/environment/environment.yml: torch==2.5.1 is below 2.13.0"
	if strings.Join(got, "\n") != want {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
}

func TestUnembeddedRecipes(t *testing.T) {
	files := []file{
		{Path: "environment/Dockerfile", Embedded: true},
		{Path: "environment/extra-requirements.txt", Embedded: false},
		{Path: "environment/pins.cfg.in", Embedded: false},
		{Path: "environment/data.bin", Embedded: false},
		{Path: "tests/test.sh", Embedded: true},
		{Path: "tests/locked.pins", Embedded: false},
		{Path: "tests/Dockerfile", Embedded: true},
		{Path: "tests/verifier.pkgs", Embedded: false},
		{Path: "tests/env.spec", Embedded: false},
		{Path: "tests/uvpins", Embedded: false},
		{Path: "tests/scratch.tmp", Embedded: false},
	}
	bodies := map[string]string{
		"environment/Dockerfile": "COPY pins.cfg.in data.bin /opt/\nRUN python -c 'import x' && pip install \\\n  -c /opt/pins.cfg.in numpy\nRUN sha256sum -c /opt/data.bin\n",
		"tests/test.sh":          "uv pip install --requirement=locked.pins\nuv run --with-requirements uvpins pytest\n",
		"tests/Dockerfile":       "ADD verifier.pkgs /tmp/v.txt\nCOPY env.spec /opt/\nRUN micromamba create -y -n v -f /tmp/v.txt && rm -f /opt/scratch.tmp \\\n && mamba env update -n v --file=/opt/env.spec\n",
	}
	got := unembeddedRecipes(files, func(rel string) ([]byte, error) { return []byte(bodies[rel]), nil })
	want := []string{
		"environment/Dockerfile installs from environment/pins.cfg.in, which is not embedded",
		"environment/extra-requirements.txt is a recipe file but is not embedded",
		"tests/Dockerfile installs from tests/env.spec, which is not embedded",
		"tests/Dockerfile installs from tests/verifier.pkgs, which is not embedded",
		"tests/test.sh installs from tests/locked.pins, which is not embedded",
		"tests/test.sh installs from tests/uvpins, which is not embedded",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBelowFloorReadsCondaLocksAndRangeSpecs(t *testing.T) {
	root := t.TempDir()
	put(t, root, "c/task/environment/linux-64.lock", "@EXPLICIT\nhttps://conda.anaconda.org/conda-forge/linux-64/pillow-12.1.1-py311h1234_0.conda#abc\nhttps://conda.anaconda.org/conda-forge/linux-64/pillow-simd-9.0.0-py311_0.conda#abc\nhttps://conda.anaconda.org/conda-forge/noarch/pytest-9.0.3-pyhd8ed1ab_0.conda#abc\nhttps://repo.anaconda.com/pkgs/main/linux-64/torch-2.5.1-py311_0.tar.bz2\n")
	put(t, root, "r/task/environment/requirements.txt", "pillow<13\npillow>=10,<=12.9\ntorch~=2.5.1\ntorch~=2.5\npytest>=8\npillow!=12.0\npytest<10\npillow<=13.0.0\n")
	ov := testOverrides(nil, nil)
	got, err := ov.belowFloor(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"c/task/environment/linux-64.lock: pillow-12.1.1 (conda lock) is below 13.0.0",
		"c/task/environment/linux-64.lock: torch-2.5.1 (conda lock) is below 2.13.0",
		"r/task/environment/requirements.txt: pillow<13 can't reach the floor 13.0.0",
		"r/task/environment/requirements.txt: pillow<=12.9 can't reach the floor 13.0.0",
		"r/task/environment/requirements.txt: torch~=2.5.1 can't reach the floor 2.13.0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	ov.Exceptions = []exception{{Bundle: "c", Package: "pillow", Path: "environment/*.lock", Reason: "t"}}
	got, _ = ov.belowFloor(root)
	for _, g := range got {
		if strings.Contains(g, "pillow-12.1.1") {
			t.Errorf("excepted conda pin still reported: %s", g)
		}
	}
}

func TestFloorCheckFailsWhenTheImagePythonIsTooOld(t *testing.T) {
	for _, c := range []struct {
		name, dockerfile string
		fails            bool
	}{
		{"python 3.10", "FROM python:3.10-slim\nRUN pip install pillow==10.0.0\n", true},
		{"ubuntu 22.04", "FROM ubuntu:22.04\nRUN pip3 install pillow==10.0.0\n", true},
		{"python 3.11", "FROM python:3.11-slim\nRUN pip install pillow==10.0.0\n", false},
		{"ubuntu 24.04", "FROM ubuntu:24.04\nRUN pip3 install pillow==10.0.0\n", false},
		{"unknown base", "FROM node:22\nRUN pip3 install pillow==10.0.0\n", false},
		{"no pin to raise", "FROM python:3.9\nRUN pip install numpy\n", false},
	} {
		src := fixture(t, map[string]string{"environment/Dockerfile": c.dockerfile})
		dst := filepath.Join(t.TempDir(), "bundle")
		err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, testOverrides(nil, nil))
		if c.fails != (err != nil) {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "needs Python 3.11 or newer") {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}

	// A sibling requirements file is judged by the Dockerfile beside it, and
	// an exception turns the check off for that package.
	src := fixture(t, map[string]string{"environment/Dockerfile": "FROM python:3.10-slim\n", "environment/requirements.txt": "pillow==10.0.0\n"})
	err := runWith(src, "v0.1.0", filepath.Join(t.TempDir(), "bundle"), &bytes.Buffer{}, testOverrides(nil, nil))
	if err == nil || !strings.Contains(err.Error(), "requirements.txt: pillow==13.0.0 needs Python 3.11") {
		t.Fatalf("err = %v", err)
	}
	ov := testOverrides(nil, nil)
	ov.Exceptions = []exception{{Bundle: "protein-fold", Package: "pillow", Reason: "t"}}
	dst := filepath.Join(t.TempDir(), "bundle")
	if err := runWith(src, "v0.1.0", dst, &bytes.Buffer{}, ov); err != nil {
		t.Fatal(err)
	}
	if got := bundleFile(t, dst, "task/environment/requirements.txt"); got != "pillow==10.0.0\n" {
		t.Errorf("requirements.txt = %q", got)
	}
}

func TestStaleExceptionsAreReported(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a/task/environment/Dockerfile", "RUN pip install pillow==12.0.0 torch==2.14.0\n")
	ov := testOverrides(nil, nil)
	ov.Exceptions = []exception{
		{Bundle: "a", Package: "pillow", Reason: "still below"},
		{Bundle: "a", Package: "torch", Reason: "torch is fine here"},
		{Bundle: "gone", Package: "pillow", Reason: "no such bundle"},
		{Bundle: "a", Package: "pillow", Path: "tests/*", Reason: "wrong path"},
	}
	stale, err := ov.staleExceptions(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 3 || stale[0].Package != "torch" || stale[1].Bundle != "gone" || stale[2].Path != "tests/*" {
		t.Fatalf("stale = %+v", stale)
	}
}

// The tests below read the committed bundle, so a bundle that drops below a
// floor, or whose two copies of a file drift apart, fails CI whether or not a
// sync produced it.

const committedBundle = "../../internal/workflow/bundle"

// The floor check reads pinned versions: "name==ver", conda explicit lock
// URLs, range specs that can't reach a floor, and Cargo.lock crates. It does
// not see packages that are only pulled in by another package and never
// pinned, so a clean result is not a statement about those.
func TestTheCommittedBundleHasNoPinBelowAFloorWithoutAnException(t *testing.T) {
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

func TestEveryExceptionStillHoldsSomethingBelowItsFloor(t *testing.T) {
	ov, err := loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	stale, err := ov.staleExceptions(committedBundle)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range stale {
		t.Errorf("stale exception %+v: nothing in the bundle is below the floor any more, so remove it", e)
	}
	for _, e := range ov.Exceptions {
		if e.Reason == "" {
			t.Errorf("exception %+v has no reason", e)
		}
	}
}

func TestOverrideFilesAreCommittedAtTheFloor(t *testing.T) {
	ov, err := loadOverrides()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range ov.Files {
		b, err := fs.ReadFile(ov.fsys, "files/"+f.Replacement)
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range ov.scanText(f.Bundle, f.Bundle+"/task/"+f.Path, string(b), string(b)) {
			if !ov.excepted(fd.Bundle, fd.Package, f.Path) {
				t.Errorf("overrides/files/%s is committed below a floor: %s", f.Replacement, fd.Msg)
			}
		}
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
			wantPinned := want
			if isRecipe(f.Path) {
				if wantPinned, err = ov.raisePins(f.Bundle, f.Path, want); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(got, wantPinned) {
				t.Errorf("%s/%s/%s is not the override in overrides/files/%s", f.Bundle, root, f.Path, f.Replacement)
			}
		}
	}
}

func TestTheCommittedBundleEmbedsEveryRecipeFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(committedBundle, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx struct{ Workflows []workflow }
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	for _, w := range idx.Workflows {
		for _, p := range unembeddedRecipes(w.Files, func(rel string) ([]byte, error) {
			return os.ReadFile(filepath.Join(committedBundle, w.Slug, "task", filepath.FromSlash(rel)))
		}) {
			t.Errorf("%s: %s", w.Slug, p)
		}
	}
	if len(idx.Workflows) < 50 {
		t.Fatalf("only %d workflows in index.json", len(idx.Workflows))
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
