package agent

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

var errNotLendable = errors.New("CLI sign-in cannot be lent on a shared machine")

// hermesProvider is a model provider a colleague's Hermes run reaches through
// its pass-through, on the key the owner gave Hermes.
type hermesProvider struct {
	KeyUpstream
	env  string // the .env variable with the key
	base string // what Hermes's model.base_url adds to the pass-through's address
}

// hermesProviders are the ones whose calls go where model.base_url says. The
// others run only for the machine's owner: they sign in by OAuth or a cloud
// SDK, are a subscription, or haven't been checked with a pass-through.
var hermesProviders = map[string]hermesProvider{
	"openai-api": {KeyUpstream{Name: "OpenAI", Base: "https://api.openai.com", Routes: []string{"GET /v1/models", "POST /v1/responses", "POST /v1/chat/completions"}}, "OPENAI_API_KEY", "/v1"},
	"openrouter": {KeyUpstream{Name: "OpenRouter", Base: "https://openrouter.ai/api", Strip: "/api", Routes: []string{"GET /v1/models", "POST /v1/chat/completions"}}, "OPENROUTER_API_KEY", "/api/v1"},
	"deepseek":   {KeyUpstream{Name: "DeepSeek", Base: "https://api.deepseek.com", Routes: []string{"GET /v1/models", "POST /v1/chat/completions"}}, "DEEPSEEK_API_KEY", "/v1"},
	"anthropic":  {KeyUpstream{Name: "Anthropic", Base: "https://api.anthropic.com", Strip: "/anthropic", XAPIKey: true, Routes: []string{"GET /v1/models", "POST /v1/messages", "POST /v1/messages/count_tokens"}}, "ANTHROPIC_API_KEY", "/anthropic"},
}

// HermesKey reads which provider the owner's active Hermes profile uses, and
// its key. ownerHome is the owner's ~/.hermes. It is errNotLendable when a
// colleague's run can't use that provider, or there is no key for it.
func HermesKey(ownerHome string) (KeyUpstream, string, error) {
	p, _, key, err := hermesOwner(ownerHome)
	return p.KeyUpstream, key, err
}

func hermesOwner(ownerHome string) (p hermesProvider, model map[string]any, key string, err error) {
	none := func(err error) (hermesProvider, map[string]any, string, error) {
		return hermesProvider{}, nil, "", err
	}
	root, err := hermesProfileRoot(filepath.Dir(ownerHome))
	if err != nil {
		return none(err)
	}
	b, err := readRegular(filepath.Join(root, "config.yaml"))
	if err != nil {
		return none(err)
	}
	var config struct {
		Model map[string]any `yaml:"model"`
	}
	if err := yaml.Unmarshal(b, &config); err != nil {
		return none(fmt.Errorf("Hermes config.yaml: %w", err))
	}
	name, _ := config.Model["provider"].(string)
	p, ok := hermesProviders[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return none(errNotLendable)
	}
	if b, err = readRegular(filepath.Join(root, ".env")); err != nil {
		return none(err)
	}
	env := dotenv(b)
	// An address of the owner's own, such as a gateway, could need more than
	// the key, and the key may be good only there.
	inConfig, _ := config.Model["base_url"].(string)
	for _, base := range []string{inConfig, env[strings.TrimSuffix(p.env, "API_KEY")+"BASE_URL"]} {
		u, err := url.Parse(strings.TrimSpace(base))
		if base != "" && (err != nil || u.Scheme+"://"+u.Host != p.origin()) {
			return none(errNotLendable)
		}
	}
	// Hermes also takes a Claude subscription's token where a key goes.
	if key = env[p.env]; key == "" || strings.HasPrefix(key, "sk-ant-oat") {
		return none(errNotLendable)
	}
	return p, config.Model, key, nil
}

func (p hermesProvider) origin() string {
	u, _ := url.Parse(p.Base)
	return u.Scheme + "://" + u.Host
}

// stageHermesGuest writes in home, a guest run's home, the owner's model and
// provider with the run's own address and key. Nothing is written when the
// provider can't be used.
func stageHermesGuest(ownerHome, home, modelURL, modelKey string) error {
	p, owner, _, err := hermesOwner(ownerHome)
	if err != nil {
		return err
	}
	model := map[string]any{"base_url": modelURL + p.base}
	for _, k := range []string{"provider", "default", "model"} {
		if v, ok := owner[k]; ok {
			model[k] = v
		}
	}
	config, err := yaml.Marshal(map[string]any{"model": model})
	if err != nil {
		return err
	}
	if err := makeGuestHome(home); err != nil {
		return err
	}
	dir := filepath.Join(home, ".hermes")
	if err := PrepareCLIStateDir(home, dir); err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(dir, "config.yaml"), config); err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, ".env"), []byte(p.env+"="+modelKey+"\n"))
}

// dotenv reads a .env's values, the last one of each winning. Comments, blank
// lines, quotes and an "export " prefix are understood.
// ponytail: line-wise; a quoted value spanning lines or with escapes is not read.
func dotenv(b []byte) map[string]string {
	values := map[string]string{}
	for line := range bytes.Lines(b) {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(line)), "export "), "=")
		if k = strings.TrimSpace(k); !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if v != "" && (v[0] == '"' || v[0] == '\'') {
			if quoted, _, closed := strings.Cut(v[1:], v[:1]); closed {
				v = quoted
			}
		} else {
			v, _, _ = strings.Cut(v, " #")
		}
		values[k] = strings.TrimSpace(v)
	}
	return values
}
