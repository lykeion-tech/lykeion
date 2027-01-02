// Package apikeys keeps the API keys that colleagues' runs use on this
// machine. They stay in one private file here: no run, log or server sees them.
package apikeys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lykeion/server/internal/configpath"
	"lykeion/server/pkg/agent"
)

// Vendors are the providers a key can be saved for.
var Vendors = []string{"anthropic", "openai", "openrouter", "deepseek"}

// provider is what saving a key for a vendor needs to know. ask is a request
// that costs nothing and only a working key gets an answer to.
type provider struct{ name, an, prefix, ask string }

var providers = map[string]provider{
	"anthropic":  {"Anthropic", "an", "sk-ant-", agent.AnthropicKeys.Base + "/v1/models"},
	"openai":     {"OpenAI", "an", "sk-", agent.OpenAIKeys.Base + "/v1/models"},
	"openrouter": {"OpenRouter", "an", "sk-or-", "https://openrouter.ai/api/v1/key"}, // it lists its models to anyone
	"deepseek":   {"DeepSeek", "a", "sk-", "https://api.deepseek.com/v1/models"},
}

// Name is the provider's own name.
func Name(vendor string) string { return providers[vendor].name }

// Known refuses a vendor no key can be saved for.
func Known(vendor string) error {
	if _, ok := providers[vendor]; !ok {
		return fmt.Errorf("unknown provider %q; use anthropic, openai, openrouter or deepseek", vendor)
	}
	return nil
}

// Load returns the saved keys by vendor. A file that others could read or
// replace isn't used.
func Load() (map[string]string, error) {
	path, err := configpath.Keys()
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode() != 0o600 {
		return nil, fmt.Errorf("%s must be a regular file only you can read (chmod 600)", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{}
	if json.Unmarshal(b, &keys) != nil || keys == nil {
		return nil, fmt.Errorf("%s is damaged; delete it and add the keys again", path)
	}
	return keys, nil
}

// Set saves vendor's key in place of the one before.
func Set(vendor, key string) error {
	keys, err := Load()
	if err != nil {
		return err
	}
	keys[vendor] = key
	return save(keys)
}

func Remove(vendor string) error {
	keys, err := Load()
	if err != nil {
		return err
	}
	if keys[vendor] == "" {
		return fmt.Errorf("no %s API key is saved", Name(vendor))
	}
	delete(keys, vendor)
	return save(keys)
}

func save(keys map[string]string) error {
	path, err := configpath.Keys()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keys-*") // made 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Shape refuses what can't be vendor's API key before it is sent anywhere.
func Shape(vendor, key string) error {
	if err := Known(vendor); err != nil {
		return err
	}
	if strings.HasPrefix(key, "sk-ant-oat") {
		return errors.New("That is a Claude subscription token, not an API key.")
	}
	p := providers[vendor]
	if len(key) < 20 || !strings.HasPrefix(key, p.prefix) ||
		p.prefix == "sk-" && (strings.HasPrefix(key, "sk-ant-") || strings.HasPrefix(key, "sk-or-")) ||
		strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fmt.Errorf("That doesn't look like %s %s API key.", p.an, p.name)
	}
	return nil
}

// Check asks the provider whether key works, with a request that costs nothing.
func Check(ctx context.Context, vendor, key string) error {
	return check(ctx, providers[vendor].ask, vendor, key)
}

func check(ctx context.Context, ask, vendor, key string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ask, nil)
	if err != nil {
		return err
	}
	if vendor == "anthropic" {
		req.Header.Set("X-Api-Key", key)
		req.Header.Set("Anthropic-Version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	// A redirect is never followed: it could take the key elsewhere.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach %s: %w", Name(vendor), err)
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusForbidden: // a restricted key may not list models
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("%s refused this key.", Name(vendor))
	}
	return fmt.Errorf("%s answered %d; try again.", Name(vendor), res.StatusCode)
}
