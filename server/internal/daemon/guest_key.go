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
		// The owner's profile says whose models it uses. Its own key is theirs.
		var err error
		if provider, vendor, err = agent.HermesProvider(agent.AccountHome(harness)); err != nil {
			d.logKeyProblem(harness, err)
			return provider, "", noKey(p)
		}
	default:
		return provider, "", fmt.Errorf("%s runs only its owner's studies: its sign-in isn't lent to colleagues", p.Name)
	}
	keys, err := apikeys.Load()
	d.logKeyProblem(harness, err)
	if keys[vendor] == "" {
		return provider, "", noKey(p)
	}
	return provider, keys[vendor], nil
}

// logKeyProblem logs why a CLI's key can't be read when that changes, not at
// every heartbeat.
func (d *daemon) logKeyProblem(harness string, err error) {
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.keyProblems[harness] == problem {
		return
	}
	if d.keyProblems == nil {
		d.keyProblems = map[string]string{}
	}
	d.keyProblems[harness] = problem
	if err != nil {
		slog.Warn("API key for colleagues' runs", "cli", harness, "error", err)
	}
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

// errKeyGone ends a colleague's run that would start its CLI again, for a
// comment or a hand-in, after the key it began with. It names the provider.
type errKeyGone string

func (e errKeyGone) Error() string {
	return "The machine's " + string(e) + " API key was removed or replaced during this run."
}
