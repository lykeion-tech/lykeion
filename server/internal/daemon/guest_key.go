package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"lykeion/server/internal/apikeys"
	"lykeion/server/pkg/agent"
)

// guestKey is the provider and the saved key a colleague's run on harness
// works on. Without one the run is refused: it never falls back to the owner's
// sign-in. The error is for the colleague, so what is wrong with the file goes
// to the log.
func (d *daemon) guestKey(harness string) (agent.KeyUpstream, string, error) {
	p, _ := agent.ProviderByKey(harness)
	vendor, provider := "", agent.KeyUpstream{}
	switch harness {
	case "claude":
		vendor, provider = "anthropic", agent.AnthropicKeys
	case "codex":
		vendor, provider = "openai", agent.OpenAIKeys
	case "hermes":
		// Hermes already works on a key: the one in the owner's ~/.hermes.
		provider, key, err := agent.HermesKey(agent.AccountHome(harness))
		if err != nil {
			slog.Warn("API key for colleagues' Hermes runs", "error", err)
			err = noKey(p)
		}
		return provider, key, err
	default:
		return provider, "", fmt.Errorf("%s runs only its owner's studies: its sign-in isn't lent to colleagues", p.Name)
	}
	keys, err := apikeys.Load()
	if err != nil {
		slog.Warn("API keys for colleagues' runs", "error", err)
	}
	if keys[vendor] == "" {
		return provider, "", noKey(p)
	}
	return provider, keys[vendor], nil
}

func noKey(p agent.Provider) error {
	return fmt.Errorf("This machine has no API key for %s, so it runs it only on its owner's studies.", p.Name)
}

// guestKeyHome is a colleague's config folder for a CLI on one key. Another
// key can be another account, whose provider would refuse this one's sessions.
func guestKeyHome(stateDir, guest, harness, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(stateDir, "guests", guest, harness+"-"+hex.EncodeToString(sum[:])[:12])
}

// guestCLI is the CLI a guest's config folder is for.
func guestCLI(cli agent.CLIPaths) string {
	harness, _, _ := strings.Cut(filepath.Base(cli.ConfigHome), "-")
	return harness
}
