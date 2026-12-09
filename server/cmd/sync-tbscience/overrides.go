package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The local layer applied after the copy. Upstream's task files are copied
// verbatim, so without it a sync would put back the vulnerable pins that were
// bumped here. overrides/pins.json says what to keep; overrides/files holds
// replacement files.
//
//go:embed overrides
var overridesFS embed.FS

// pin is a version floor. Any "name==version" below it in a bundled file is
// raised to it. Versions at or above it are left alone.
type pin struct {
	Package string `json:"package"`
	Version string `json:"version"`
	// Bundles limits the pin to these slugs. Empty means every bundle.
	Bundles []string `json:"bundles,omitempty"`
	// Hashes replace the "--hash=sha256:" lines after a raised pin in a
	// hash-locked requirements file. A hash-locked pin without hashes fails.
	Hashes []string `json:"hashes,omitempty"`
	// Checksum is the Cargo.lock checksum of the crate at Version. A pin with
	// one is a crate pin; without one it is a Python package pin.
	Checksum string `json:"checksum,omitempty"`
	// RequiresPython is the oldest Python ("3.11") the pinned version runs on.
	// The floor check fails when a bundle image with an older Python holds the
	// pin, so a raise can't produce a pin that doesn't install.
	RequiresPython string `json:"requires_python,omitempty"`
	Reason         string `json:"reason"`
}

// fileOverride replaces one bundled file. UpstreamSHA256 is the hash of the
// upstream file it was written against: if upstream changes the file, the
// sync stops so the replacement is looked at again.
type fileOverride struct {
	Bundle         string `json:"bundle"`
	Path           string `json:"path"`
	UpstreamSHA256 string `json:"upstream_sha256"`
	Replacement    string `json:"replacement"`
	Reason         string `json:"reason"`
}

// exception keeps one package in one bundle at its upstream version: the sync
// doesn't raise it and the floor check doesn't flag it. Reason says why and
// where the follow-up is. An exception that no longer holds anything below its
// floor is stale and fails the committed-bundle test.
type exception struct {
	Bundle  string `json:"bundle"`
	Package string `json:"package"`
	// Path limits the exception to files at this path under task/ (a
	// path.Match pattern). Empty means every file in the bundle.
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

type overrides struct {
	Pins       []pin          `json:"pins"`
	Files      []fileOverride `json:"files"`
	Exceptions []exception    `json:"exceptions"`
	fsys       fs.FS
}

func loadOverrides() (overrides, error) {
	sub, err := fs.Sub(overridesFS, "overrides")
	if err != nil {
		return overrides{}, err
	}
	return parseOverrides(sub)
}

func parseOverrides(fsys fs.FS) (overrides, error) {
	b, err := fs.ReadFile(fsys, "pins.json")
	if err != nil {
		return overrides{}, err
	}
	var ov overrides
	if err := json.Unmarshal(b, &ov); err != nil {
		return ov, fmt.Errorf("overrides/pins.json: %w", err)
	}
	ov.fsys = fsys
	for _, p := range ov.Pins {
		if p.Package == "" || p.Version == "" || p.Reason == "" {
			return ov, fmt.Errorf("overrides/pins.json: pin %+v needs a package, version and reason", p)
		}
	}
	return ov, nil
}

func (p pin) applies(slug string) bool {
	return len(p.Bundles) == 0 || slices.Contains(p.Bundles, slug)
}

// excepted reports whether pkg in the file at rel (relative to task/) of the
// bundle is kept at its upstream version.
func (ov overrides) excepted(slug, pkg, rel string) bool {
	return slices.ContainsFunc(ov.Exceptions, func(e exception) bool {
		return e.Bundle == slug && normName(e.Package) == normName(pkg) && e.covers(rel)
	})
}

func (e exception) covers(rel string) bool {
	if e.Path == "" {
		return true
	}
	ok, _ := path.Match(e.Path, rel)
	return ok
}

// apply returns the body of one bundled file after the local layer: the file
// replacement first, then the pin floors.
func (ov overrides) apply(slug, rel string, body []byte) ([]byte, error) {
	for _, f := range ov.Files {
		if f.Bundle != slug || f.Path != rel {
			continue
		}
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != f.UpstreamSHA256 {
			return nil, fmt.Errorf("%s/%s changed upstream (sha256 %x, the override was written against %s); review overrides/%s and update upstream_sha256", slug, rel, sum, f.UpstreamSHA256, f.Replacement)
		}
		repl, err := fs.ReadFile(ov.fsys, path.Join("files", f.Replacement))
		if err != nil {
			return nil, err
		}
		body = repl
	}
	if !isRecipe(rel) {
		return body, nil
	}
	if path.Base(rel) == "Cargo.lock" {
		return ov.raiseCrates(slug, rel, body), nil
	}
	return ov.raisePins(slug, rel, body)
}

// recipePatterns name the files that install software. One list serves both
// the copy (every recipe file is embedded, so nothing a Dockerfile installs
// from is only listed) and the raise (pins are raised only in these files).
var recipePatterns = []string{
	"Dockerfile*", "*.sh",
	// pip and uv
	"requirements*", "*requirements*.txt", "constraints*", "*constraints*.txt", "pyproject.toml", "setup.py", "setup.cfg",
	// lock files of every kind: requirements.lock, poetry.lock, uv.lock, Cargo.lock, conda-linux-64.lock, renv.lock ...
	"*.lock", "*lock*.txt",
	// conda, mamba, micromamba
	"environment*.yml", "environment*.yaml", "*conda*.yml", "*conda*.yaml",
	// pipenv, poetry, pixi, npm, Cargo, Go, Lean (lake), R
	"Pipfile*", "pixi.toml", "package.json", "package-lock.json", "Cargo.toml", "go.mod", "go.sum",
	"lake-manifest.json", "lean-toolchain", "DESCRIPTION",
}

// isRecipe reports whether a file is one that installs software, which is
// where pins are raised. Code and prose that merely mention a version are left
// as upstream wrote them; the floor check still looks at code.
func isRecipe(rel string) bool {
	name := path.Base(rel)
	for _, pat := range recipePatterns {
		if ok, _ := path.Match(pat, name); ok {
			return true
		}
	}
	return false
}

// isProse reports whether a file only documents: the floor check skips it.
func isProse(rel string) bool {
	switch path.Ext(rel) {
	case ".md", ".rst", ".txt":
		return !isRecipe(rel)
	}
	return false
}

// normName is the PEP 503 form of a package name.
func normName(n string) string {
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(n))
}

var versionRE = `[0-9][0-9A-Za-z.]*(?:\+[0-9A-Za-z.]+)?`

// pinRE matches `name==version` and `name[extra]==version` for one package,
// whatever separator the name uses. Group 1 is the character before the name.
func pinRE(pkg string) *regexp.Regexp {
	parts := strings.FieldsFunc(pkg, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.-])(` + strings.Join(parts, `[-_.]`) + `(?:\[[^\]]*\])?\s*===?\s*)(` + versionRE + `)`)
}

var versionPartsRE = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)*)(?:[-_.]?(a|alpha|b|beta|c|rc|pre|preview)[-_.]?([0-9]*))?(?:[-_.]?(post|rev|r)[-_.]?([0-9]*))?(?:[-_.]?(dev)[-_.]?([0-9]*))?`)

// compareVersions orders PEP 440 style versions: the numbers first, then
// dev < alpha < beta < rc < release < post. A local "+cpu" suffix is ignored.
func compareVersions(a, b string) int {
	type key struct {
		rel            []int
		pre, preN      int
		post, dev, dvN int
	}
	parse := func(v string) key {
		v, _, _ = strings.Cut(v, "+")
		m := versionPartsRE.FindStringSubmatch(v)
		if m == nil {
			return key{pre: 9}
		}
		num := func(s string) int {
			n, _ := strconv.Atoi(s)
			return n
		}
		var k key
		for _, p := range strings.Split(m[1], ".") {
			k.rel = append(k.rel, num(p))
		}
		k.pre = 4 // a final release
		switch strings.ToLower(m[2]) {
		case "a", "alpha":
			k.pre, k.preN = 1, num(m[3])
		case "b", "beta":
			k.pre, k.preN = 2, num(m[3])
		case "c", "rc", "pre", "preview":
			k.pre, k.preN = 3, num(m[3])
		}
		if m[2] == "" && m[6] != "" {
			k.pre = 0 // 1.0.dev1 sorts below 1.0a1
		}
		k.post = -1
		if m[4] != "" {
			k.post = num(m[5])
		}
		k.dvN = 1 << 30
		if m[6] != "" {
			k.dvN = num(m[7])
		}
		return k
	}
	x, y := parse(a), parse(b)
	for i := 0; i < max(len(x.rel), len(y.rel)); i++ {
		var p, q int
		if i < len(x.rel) {
			p = x.rel[i]
		}
		if i < len(y.rel) {
			q = y.rel[i]
		}
		if p != q {
			return p - q
		}
	}
	for _, d := range []int{x.pre - y.pre, x.preN - y.preN, x.post - y.post, x.dvN - y.dvN} {
		if d != 0 {
			return d
		}
	}
	return 0
}

func localSuffix(v string) string {
	_, suffix, ok := strings.Cut(v, "+")
	if !ok {
		return ""
	}
	return "+" + suffix
}

var hashLineRE = regexp.MustCompile(`^(\s+)--hash=\S+`)

func (ov overrides) raisePins(slug, rel string, body []byte) ([]byte, error) {
	lines := strings.Split(string(body), "\n")
	changed := false
	for _, p := range ov.Pins {
		if p.Checksum != "" || !p.applies(slug) || ov.excepted(slug, p.Package, rel) {
			continue
		}
		re := pinRE(p.Package)
		for i := 0; i < len(lines); i++ {
			ms := re.FindAllStringSubmatchIndex(lines[i], -1)
			if len(ms) == 0 {
				continue
			}
			line, raised := lines[i], false
			for j := len(ms) - 1; j >= 0; j-- {
				m := ms[j]
				if compareVersions(line[m[6]:m[7]], p.Version) >= 0 {
					continue
				}
				line = line[:m[6]] + p.Version + localSuffix(line[m[6]:m[7]]) + line[m[7]:]
				raised = true
			}
			if !raised {
				continue
			}
			lines[i], changed = line, true
			if at := strings.Index(line, " --hash="); at >= 0 {
				// Hashes on the pin's own line: "name==1.0 --hash=sha256:aa".
				if len(p.Hashes) == 0 {
					return nil, fmt.Errorf("%s/%s: %s is hash-locked and the %s pin has no hashes", slug, rel, p.Package, p.Version)
				}
				end := i + 1
				for end < len(lines) && hashLineRE.MatchString(lines[end]) {
					end++
				}
				cont := strings.HasSuffix(strings.TrimRight(lines[end-1], " "), `\`)
				nl := line[:at]
				for _, h := range p.Hashes {
					nl += " --hash=" + h
				}
				if cont {
					nl += " \\"
				}
				lines = slices.Concat(lines[:i], []string{nl}, lines[end:])
				continue
			}
			if i+1 < len(lines) && hashLineRE.MatchString(lines[i+1]) {
				if len(p.Hashes) == 0 {
					return nil, fmt.Errorf("%s/%s: %s is hash-locked and the %s pin has no hashes", slug, rel, p.Package, p.Version)
				}
				end := i + 1
				for end < len(lines) && hashLineRE.MatchString(lines[end]) {
					end++
				}
				indent := hashLineRE.FindStringSubmatch(lines[i+1])[1]
				cont := strings.HasSuffix(strings.TrimRight(lines[end-1], " "), `\`)
				var hl []string
				for k, h := range p.Hashes {
					l := indent + "--hash=" + h
					if k < len(p.Hashes)-1 || cont {
						l += " \\"
					}
					hl = append(hl, l)
				}
				lines = slices.Concat(lines[:i+1], hl, lines[end:])
				i += len(hl)
			}
		}
	}
	if !changed {
		return body, nil
	}
	return []byte(strings.Join(lines, "\n")), nil
}

var cargoBlockRE = regexp.MustCompile(`(?m)^name = "([^"]+)"\nversion = "([^"]+)"\n(source = "[^"]*"\n)?(checksum = ")([0-9a-f]+)(")`)

func (ov overrides) raiseCrates(slug, rel string, body []byte) []byte {
	out := cargoBlockRE.ReplaceAllStringFunc(string(body), func(block string) string {
		m := cargoBlockRE.FindStringSubmatch(block)
		for _, p := range ov.Pins {
			if p.Checksum == "" || p.Package != m[1] || !p.applies(slug) || ov.excepted(slug, p.Package, rel) || compareVersions(m[2], p.Version) >= 0 {
				continue
			}
			return strings.Replace(strings.Replace(block, `version = "`+m[2]+`"`, `version = "`+p.Version+`"`, 1), m[5], p.Checksum, 1)
		}
		return block
	})
	return []byte(out)
}

// finding is one pin that the floor check objects to.
type finding struct {
	Bundle, Package, Msg string
	File                 string // relative to task/, whichever copy it was found in
}

var (
	// condaRE matches a conda explicit lock URL: .../pillow-12.1.1-py311_0.conda
	condaRE = regexp.MustCompile(`/([^/\s#]+)-([^-/\s#]+)-[^-/\s#]+\.(?:conda|tar\.bz2)\b`)
	// condaYAMLRE matches a conda environment file pin: "  - pillow=12.1.1".
	condaYAMLRE = regexp.MustCompile(`(?m)^\s*-\s*([A-Za-z0-9_.-]+)\s*=\s*(` + versionRE + `)`)
	// fromRE matches a Dockerfile base image that fixes the Python version.
	fromRE = regexp.MustCompile(`(?im)^\s*FROM\s+(?:--platform=\S+\s+)?(python|ubuntu):([0-9]+\.[0-9]+)`)
	// clauseRE matches one version clause of a range spec.
	clauseRE = regexp.MustCompile(`^\s*(<=|<|~=|>=|>|!=)\s*(` + versionRE + `)`)
)

// ubuntuPython is the system Python of an Ubuntu base image.
var ubuntuPython = map[string]string{"18.04": "3.6", "20.04": "3.8", "22.04": "3.10", "24.04": "3.12"}

// imagePython returns the oldest Python the base images in a Dockerfile fix,
// or "" if none of them does (other bases, or no Dockerfile).
func imagePython(dockerfile string) string {
	oldest := ""
	for _, m := range fromRE.FindAllStringSubmatch(dockerfile, -1) {
		v := m[2]
		if strings.EqualFold(m[1], "ubuntu") {
			if v = ubuntuPython[v]; v == "" {
				continue
			}
		}
		if oldest == "" || compareVersions(v, oldest) < 0 {
			oldest = v
		}
	}
	return oldest
}

// rangeRE matches a package followed by its version specifiers, e.g.
// "pillow>=10,<13" or "pillow[extra]~=12.1".
func rangeRE(pkg string) *regexp.Regexp {
	parts := strings.FieldsFunc(pkg, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	clause := `(?:<=|<|~=|>=|>|!=)\s*` + versionRE
	return regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_.-])` + strings.Join(parts, `[-_.]`) + `(?:\[[^\]]*\])?\s*(` + clause + `(?:\s*,\s*` + clause + `)*)`)
}

// excludesFloor reports whether a version clause can only match versions
// below the floor.
func excludesFloor(op, v, floor string) bool {
	switch op {
	case "<":
		return compareVersions(v, floor) <= 0
	case "<=":
		return compareVersions(v, floor) < 0
	case "~=":
		// ~=2.1.3 means >=2.1.3,<2.2 ; ~=2.1 means >=2.1,<3
		segs := strings.Split(strings.Split(v, "+")[0], ".")
		if len(segs) < 2 {
			return false
		}
		segs = segs[:len(segs)-1]
		n, err := strconv.Atoi(segs[len(segs)-1])
		if err != nil {
			return false
		}
		segs[len(segs)-1] = strconv.Itoa(n + 1)
		return compareVersions(strings.Join(segs, "."), floor) <= 0
	}
	return false
}

// taskRel turns "bundle/task/x" or "bundle/skill/references/x" into "x".
func taskRel(rel string) string {
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) < 3 {
		return rel
	}
	return strings.TrimPrefix(parts[2], "references/")
}

// scanText returns what the floor check objects to in one bundled file.
// dockerfiles is the text of the Dockerfile(s) that build with it, for the
// Python version check. Exceptions are not looked at here.
func (ov overrides) scanText(slug, rel, text, dockerfiles string) []finding {
	var out []finding
	add := func(pn pin, format string, a ...any) {
		out = append(out, finding{slug, pn.Package, fmt.Sprintf("%s: %s", rel, fmt.Sprintf(format, a...)), taskRel(rel)})
	}
	if isProse(rel) || path.Base(rel) == "index.json" {
		return nil
	}
	image := imagePython(dockerfiles)
	for _, pn := range ov.Pins {
		if !pn.applies(slug) {
			continue
		}
		if pn.Checksum != "" {
			if path.Base(rel) == "Cargo.lock" {
				for _, m := range cargoBlockRE.FindAllStringSubmatch(text, -1) {
					if m[1] == pn.Package && compareVersions(m[2], pn.Version) < 0 {
						add(pn, "%s %s is below %s", pn.Package, m[2], pn.Version)
					}
				}
			}
			continue
		}
		for _, m := range pinRE(pn.Package).FindAllStringSubmatch(text, -1) {
			switch {
			case compareVersions(m[3], pn.Version) < 0:
				add(pn, "%s==%s is below %s", pn.Package, m[3], pn.Version)
			case pn.RequiresPython != "" && image != "" && compareVersions(image, pn.RequiresPython) < 0:
				add(pn, "%s==%s needs Python %s or newer, but the image is Python %s", pn.Package, m[3], pn.RequiresPython, image)
			}
		}
		if ext := path.Ext(rel); ext == ".yml" || ext == ".yaml" {
			for _, m := range condaYAMLRE.FindAllStringSubmatch(text, -1) {
				if normName(m[1]) == normName(pn.Package) && compareVersions(m[2], pn.Version) < 0 {
					add(pn, "%s=%s (conda environment) is below %s", pn.Package, m[2], pn.Version)
				}
			}
		}
		for _, m := range condaRE.FindAllStringSubmatch(text, -1) {
			if normName(m[1]) == normName(pn.Package) && compareVersions(m[2], pn.Version) < 0 {
				add(pn, "%s-%s (conda lock) is below %s", pn.Package, m[2], pn.Version)
			}
		}
		for _, m := range rangeRE(pn.Package).FindAllStringSubmatch(text, -1) {
			for _, c := range strings.Split(m[1], ",") {
				if cm := clauseRE.FindStringSubmatch(c); cm != nil && excludesFloor(cm[1], cm[2], pn.Version) {
					add(pn, "%s%s%s can't reach the floor %s", pn.Package, cm[1], cm[2], pn.Version)
				}
			}
		}
	}
	return out
}

// findings walks root, which holds one folder per bundle, each with task/ and
// skill/ folders as in the committed bundle, and returns every pin the floor
// check objects to. With honour, pins listed in exceptions are left out.
func (ov overrides) findings(root string, honour bool) ([]finding, error) {
	var found []finding
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) < 3 || (parts[1] != "task" && parts[1] != "skill") {
			return nil
		}
		b, err := readIfText(p)
		if err != nil || b == nil {
			return err
		}
		var dockerfiles string
		if strings.HasPrefix(path.Base(rel), "Dockerfile") {
			dockerfiles = string(b)
		} else if sibs, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "Dockerfile*")); len(sibs) > 0 {
			for _, sib := range sibs {
				if sb, err := readIfText(sib); err == nil {
					dockerfiles += string(sb) + "\n"
				}
			}
		}
		for _, f := range ov.scanText(parts[0], filepath.ToSlash(rel), string(b), dockerfiles) {
			if !honour || !ov.excepted(f.Bundle, f.Package, f.File) {
				found = append(found, f)
			}
		}
		return nil
	})
	return found, err
}

// belowFloor lists every pin under root the floor check objects to, minus the
// excepted ones.
func (ov overrides) belowFloor(root string) ([]string, error) {
	found, err := ov.findings(root, true)
	var msgs []string
	for _, f := range found {
		msgs = append(msgs, f.Msg)
	}
	slices.Sort(msgs)
	return slices.Compact(msgs), err
}

// staleExceptions lists exceptions that no longer hold anything below its
// floor under root.
func (ov overrides) staleExceptions(root string) ([]exception, error) {
	all, err := ov.findings(root, false)
	var stale []exception
	for _, e := range ov.Exceptions {
		if !slices.ContainsFunc(all, func(f finding) bool {
			return f.Bundle == e.Bundle && normName(f.Package) == normName(e.Package) && e.covers(f.File)
		}) {
			stale = append(stale, e)
		}
	}
	return stale, err
}

// readIfText reads a file, or returns nil for one that is binary or too big
// to have been embedded.
func readIfText(p string) ([]byte, error) {
	info, err := os.Stat(p)
	if err != nil || info.Size() > maxEmbed {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil || !utf8.Valid(b) || bytes.Contains(b, []byte{0}) {
		return nil, err
	}
	return b, nil
}

var (
	copyRE = regexp.MustCompile(`(?i)^(?:COPY|ADD)\s+(.*)$`)
	// pipRefRE is a file pip or uv installs from: -r/-c and their long forms,
	// and uv's --with-requirements.
	pipRefRE = regexp.MustCompile(`(?:^|\s)(?:-r|-c|--requirements?|--constraints?|--with-requirements)(?:=|\s+)([^\s"'\\;&|]+)`)
	// condaRefRE is a file conda, mamba or micromamba installs from:
	// create/install --file, and env create/update -f.
	condaRefRE = regexp.MustCompile(`(?:^|\s)(?:-f|--file)(?:=|\s+)([^\s"'\\;&|]+)`)
	condaCmdRE = regexp.MustCompile(`(?:^|[\s/])(?:conda|mamba|micromamba)\s`)
	pipCmdRE   = regexp.MustCompile(`(?:^|[\s/])(?:pip3?|uv)\s`)
	segmentRE  = regexp.MustCompile(`&&|\|\||;|\|`)
)

// unembeddedRecipes lists the recipe files of one bundle that are only listed:
// any file the recipe patterns name, and any file a Dockerfile or shell
// script installs from with -r/-c (followed through COPY). Each of those has
// to be embedded, or its pins escape both the raise and the floor check.
// read returns an embedded file's body by its path relative to task/.
func unembeddedRecipes(files []file, read func(rel string) ([]byte, error)) []string {
	listed := map[string]file{}
	for _, f := range files {
		listed[f.Path] = f
	}
	var out []string
	for _, f := range files {
		if isRecipe(f.Path) && !f.Embedded {
			out = append(out, f.Path+" is a recipe file but is not embedded")
		}
	}
	for _, f := range files {
		base := path.Base(f.Path)
		if !f.Embedded || !(strings.HasPrefix(base, "Dockerfile") || strings.HasSuffix(base, ".sh")) {
			continue
		}
		body, err := read(f.Path)
		if err != nil {
			out = append(out, fmt.Sprintf("%s: %v", f.Path, err))
			continue
		}
		dir := path.Dir(f.Path)
		text := strings.ReplaceAll(string(body), "\\\n", " ")
		copied := map[string]string{} // destination in the image -> source in the build context
		for _, line := range strings.Split(text, "\n") {
			m := copyRE.FindStringSubmatch(strings.TrimSpace(line))
			if m == nil {
				continue
			}
			var args []string
			for _, a := range strings.Fields(m[1]) {
				if !strings.HasPrefix(a, "--") {
					args = append(args, a)
				}
			}
			if len(args) < 2 {
				continue
			}
			dst := args[len(args)-1]
			for _, src := range args[:len(args)-1] {
				if strings.HasSuffix(dst, "/") || len(args) > 2 {
					copied[path.Join(dst, path.Base(src))] = src
				} else {
					copied[dst] = src
				}
			}
		}
		for _, line := range strings.Split(text, "\n") {
			for _, seg := range segmentRE.Split(line, -1) {
				var refs [][]string
				switch {
				case condaCmdRE.MatchString(seg):
					refs = condaRefRE.FindAllStringSubmatch(seg, -1)
				case pipCmdRE.MatchString(seg):
					refs = pipRefRE.FindAllStringSubmatch(seg, -1)
				}
				for _, m := range refs {
					ref := m[1]
					if src, ok := copied[ref]; ok {
						ref = src
					}
					for _, cand := range []string{path.Join(dir, ref), path.Join(dir, path.Base(ref))} {
						if lf, ok := listed[cand]; ok && !lf.Embedded {
							out = append(out, fmt.Sprintf("%s installs from %s, which is not embedded", f.Path, cand))
							break
						}
					}
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
