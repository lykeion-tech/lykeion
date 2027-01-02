package agent

import (
	"os"
	"path/filepath"
)

// AccountHome returns the owner's configured CLI home before a run overrides
// it. For an ACP provider it is the registry's ConfigDir in the owner's home.
func AccountHome(harness string) string {
	if p, ok := ProviderByKey(harness); ok && p.Protocol == ProtocolACP {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, p.ConfigDir)
	}
	return accountHome(harness)
}

// TakesAPIKey says whether a CLI can work on an API key the machine's owner
// saved, the only way a colleague's run works. A subscription is its owner's
// alone, so it is never lent.
func TakesAPIKey(harness string) bool {
	return harness == "claude" || harness == "codex" || harness == "hermes"
}
