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

// GuestCapable says whether a CLI's sign-in can be lent to a shared machine's
// guest runs: Claude and Codex, and an ACP provider whose sign-in is plain
// files the registry names.
func GuestCapable(key string) bool {
	p, ok := ProviderByKey(key)
	return ok && (p.Protocol != ProtocolACP || len(p.SignIn) > 0)
}

// GuestAuthEnv refuses unsupported platforms before accessing any sign-in.
// Linux uses only the credential file prepared in the guest's config home.
func GuestAuthEnv(_ context.Context, _ string) ([]string, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("shared CLI sign-in requires Linux")
	}
	return nil, nil
}
