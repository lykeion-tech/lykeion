package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

// GuestCapable says whether a shared machine may run a CLI for a colleague:
// only one that works with an API key. A subscription is its owner's alone, so
// it is never lent. The SQL function lends_key says the same to the claim.
func GuestCapable(key string) bool { return key == "hermes" }

// GuestAuthEnv refuses unsupported platforms before reading any key.
// Linux uses only the key prepared in the guest's config home.
func GuestAuthEnv(_ context.Context, _ string) ([]string, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("shared CLI sign-in requires Linux")
	}
	return nil, nil
}
