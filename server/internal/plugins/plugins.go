package plugins

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

//go:embed apps.gen.json
var appsJSON []byte

type Tenant struct {
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

type KeyField struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Header   string `json:"header"`
	Prefix   string `json:"prefix"`
	Hint     string `json:"hint"`
	DocsURL  string `json:"docsUrl"`
	Optional bool   `json:"optional,omitempty"`
}

type SecretField struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Env     string `json:"env"`
	Hint    string `json:"hint"`
	DocsURL string `json:"docsUrl"`
}

// Connection is the union of the five connection kinds; only the fields of Kind are set.
type Connection struct {
	Kind         string            `json:"kind"`
	URL          string            `json:"url,omitempty"`
	Client       string            `json:"client,omitempty"`
	Tenant       *Tenant           `json:"tenant,omitempty"`
	Fields       []KeyField        `json:"fields,omitempty"`
	Command      string            `json:"command,omitempty"`
	Args         []string          `json:"args,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	SecretFields []SecretField     `json:"secretFields,omitempty"`
	SettingsTab  string            `json:"settingsTab,omitempty"`
}

type App struct {
	Slug       string     `json:"slug"`
	Name       string     `json:"name"`
	Category   string     `json:"category"`
	Connection Connection `json:"connection"`
}

var (
	ErrUnknownApp    = errors.New("unknown plugin")
	ErrInvalidTenant = errors.New("invalid tenant")
	tenantPattern    = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

// Apps lists the 15 catalog apps in catalog.json order. The decoder ignores the marketing fields the server never uses.
func Apps() ([]App, error) { return loadApps() }

var loadApps = sync.OnceValues(func() ([]App, error) {
	var file struct {
		Apps []App `json:"apps"`
	}
	if err := json.Unmarshal(appsJSON, &file); err != nil {
		return nil, fmt.Errorf("plugins: apps.gen.json: %w", err)
	}
	kinds := map[string]bool{"native": true, "oauth": true, "key": true, "local": true, "cli-guided": true}
	for _, a := range file.Apps {
		if !kinds[a.Connection.Kind] {
			return nil, fmt.Errorf("plugins: %s has unknown connection kind %q", a.Slug, a.Connection.Kind)
		}
		if a.Connection.URL != "" && !strings.HasPrefix(a.Connection.URL, "https://") {
			return nil, fmt.Errorf("plugins: %s url must be https", a.Slug)
		}
	}
	return file.Apps, nil
})

// Lookup finds an app by slug.
func Lookup(slug string) (App, error) {
	apps, err := Apps()
	if err != nil {
		return App{}, err
	}
	for _, a := range apps {
		if a.Slug == slug {
			return a, nil
		}
	}
	return App{}, ErrUnknownApp
}

// Managed lists the apps that Lykeion connects itself: every kind except native and cli-guided.
func Managed() ([]App, error) {
	apps, err := Apps()
	if err != nil {
		return nil, err
	}
	var out []App
	for _, a := range apps {
		if a.Connection.Kind != "native" && a.Connection.Kind != "cli-guided" {
			out = append(out, a)
		}
	}
	return out, nil
}

// ValidTenant reports whether t may stand in the {tenant} token: one DNS label, lowercase letters, digits and inner hyphens, 1 to 63 characters.
func ValidTenant(t string) bool { return tenantPattern.MatchString(t) }

// ServerURL is the MCP address of the app, with {tenant} replaced when the app has one.
func (a App) ServerURL(tenant string) (string, error) {
	if !strings.Contains(a.Connection.URL, "{tenant}") {
		return a.Connection.URL, nil
	}
	if !ValidTenant(tenant) {
		return "", ErrInvalidTenant
	}
	return strings.Replace(a.Connection.URL, "{tenant}", tenant, 1), nil
}
