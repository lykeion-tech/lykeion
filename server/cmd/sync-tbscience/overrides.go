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
	Reason   string `json:"reason"`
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

// exception is a pin the floor check lets stay below its floor.
type exception struct {
	Bundle  string `json:"bundle"`
	Package string `json:"package"`
	Reason  string `json:"reason"`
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

func (ov overrides) excepted(slug, pkg string) bool {
	return slices.ContainsFunc(ov.Exceptions, func(e exception) bool {
		return e.Bundle == slug && normName(e.Package) == normName(pkg)
	})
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
	if path.Base(rel) == "Cargo.lock" {
		return ov.raiseCrates(slug, rel, body)
	}
	return ov.raisePins(slug, rel, body)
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

// compareVersions compares dotted numeric versions; a local "+cpu" suffix and
// any letters after a number are ignored.
func compareVersions(a, b string) int {
	seg := func(v string) []int {
		v, _, _ = strings.Cut(v, "+")
		var out []int
		for _, s := range strings.Split(v, ".") {
			n := 0
			for _, r := range s {
				if r < '0' || r > '9' {
					break
				}
				n = n*10 + int(r-'0')
			}
			out = append(out, n)
		}
		return out
	}
	x, y := seg(a), seg(b)
	for i := 0; i < max(len(x), len(y)); i++ {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			return p - q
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
		if p.Checksum != "" || !p.applies(slug) {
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

func (ov overrides) raiseCrates(slug, rel string, body []byte) ([]byte, error) {
	var err error
	out := cargoBlockRE.ReplaceAllStringFunc(string(body), func(block string) string {
		m := cargoBlockRE.FindStringSubmatch(block)
		for _, p := range ov.Pins {
			if p.Checksum == "" || p.Package != m[1] || !p.applies(slug) || compareVersions(m[2], p.Version) >= 0 {
				continue
			}
			return strings.Replace(strings.Replace(block, `version = "`+m[2]+`"`, `version = "`+p.Version+`"`, 1), m[5], p.Checksum, 1)
		}
		return block
	})
	return []byte(out), err
}

// belowFloor lists every pin in the bundled files under root that is under
// its floor and not excepted. root holds one folder per bundle, each with
// task/ and skill/ folders, as in the committed bundle.
func (ov overrides) belowFloor(root string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) < 3 || (parts[1] != "task" && parts[1] != "skill") || path.Base(rel) == "index.json" {
			return nil
		}
		slug := parts[0]
		b, err := readIfText(p)
		if err != nil || b == nil {
			return err
		}
		text := string(b)
		for _, pn := range ov.Pins {
			if !pn.applies(slug) || ov.excepted(slug, pn.Package) {
				continue
			}
			if pn.Checksum != "" {
				if path.Base(rel) != "Cargo.lock" {
					continue
				}
				for _, m := range cargoBlockRE.FindAllStringSubmatch(text, -1) {
					if m[1] == pn.Package && compareVersions(m[2], pn.Version) < 0 {
						found = append(found, fmt.Sprintf("%s: %s %s is below %s", filepath.ToSlash(rel), pn.Package, m[2], pn.Version))
					}
				}
				continue
			}
			for _, m := range pinRE(pn.Package).FindAllStringSubmatch(text, -1) {
				if compareVersions(m[3], pn.Version) < 0 {
					found = append(found, fmt.Sprintf("%s: %s==%s is below %s", filepath.ToSlash(rel), pn.Package, m[3], pn.Version))
				}
			}
		}
		return nil
	})
	slices.Sort(found)
	return found, err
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
