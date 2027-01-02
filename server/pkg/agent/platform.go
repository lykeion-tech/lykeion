package agent

import (
	"context"
	"runtime"
)

// GuestIsolationProtocol identifies the enforced Linux guest launch boundary.
const GuestIsolationProtocol = "linux-v1"

// OutputAttestationProtocol advertises script output receipts and scoped replay.
const OutputAttestationProtocol = "json-output-v1"

// LeanCheckProtocol advertises check_lean and its recheck in a rerun.
const LeanCheckProtocol = "lean-check-v1"

// ProofProtocol advertises that the daemon works proofs: their checks and
// their recheck.
const ProofProtocol = "proof-v1"

// WorkModelProtocol advertises that the daemon can run a study's work model:
// OpenCode without its own tools, and its real cost counted.
const WorkModelProtocol = "work-model-v1"

// Platform is what a daemon reports about the machine its runtimes run on,
// for people reading a run. An empty field was not detected; none is guessed.
type Platform struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Kernel string `json:"kernel"`
	// Language is the Python the machine runs agents' scripts with, as it
	// reports its own version.
	Language string `json:"language"`
	// CodexSteering says the daemon takes comments into a running Codex
	// turn (LYK_CODEX_STEERING=1); the server then counts such a turn as
	// taking its owner's messages itself.
	CodexSteering bool `json:"codex_steering,omitempty"`
	// WorkModels says the daemon can run a study's work model. It comes in the
	// URL, not here: an older server refuses a field it doesn't know.
	WorkModels bool `json:"-"`
	// APIKeyCLIs are the CLIs the machine has an API key for, which colleagues'
	// runs use. They come in the URL too.
	APIKeyCLIs []string `json:"-"`
}

// DetectPlatform reads the machine's platform once, at daemon start.
func DetectPlatform(ctx context.Context) Platform {
	p := Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if runtime.GOOS != "windows" {
		p.Kernel = probe(ctx, "uname", "-sr")
	}
	for _, bin := range []string{"python3", "python"} {
		if p.Language = probe(ctx, bin, "--version"); p.Language != "" {
			break
		}
	}
	return p
}

// Clean caps each field at what the server stores.
func (p Platform) Clean() Platform {
	return Platform{OS: capRunes(p.OS, 32), Arch: capRunes(p.Arch, 32), Kernel: VersionLine(p.Kernel), Language: VersionLine(p.Language), CodexSteering: p.CodexSteering, WorkModels: p.WorkModels, APIKeyCLIs: p.APIKeyCLIs}
}

func capRunes(s string, n int) string {
	s = VersionLine(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
