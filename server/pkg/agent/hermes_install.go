package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// A Hermes run starts on the owner's installed dependency environment
// directly, as upstream's sandbox launchers do (NousResearch/hermes-agent
// website/docs/reference/environment-variables.md HERMES_INSTALL_STATE_DIR),
// never through the `hermes` launcher: the launcher's store Python selects
// its environment from <data root>/installs/<key>, and with the run's
// HERMES_HOME outside ~/.hermes that root is the run's own home, where
// Hermes would build a fresh environment each run (pm/environments.py
// dependency_home_root, owning_home_root; hermes_cli/venv_sync.py
// _prepare_borrowed_launch). Upstream:
//   - scripts/install.sh: the checkout is ~/.hermes/hermes-agent.
//   - pm/environments.py install_key: installs/<sha256(realpath(checkout))[:16]>;
//     _read_recorded_venv: facts.json packages.venv.environment, a venv
//     under that folder's environments/.
//   - hermes_cli/_launchers.py runtime_command: the entry hermesEntry runs.
//   - pm/environments.py named_install_state_dir: under
//     HERMES_INSTALL_STATE_DIR Hermes keeps that interpreter, selects
//     nothing and repairs nothing (venv_sync.py prepare_launch), and its
//     gateway child reuses it (gateway_runtime_start.py _daemon_python).
//
// Known limit: the run holds no lease on the generation, so an owner's
// `hermes update` collecting it could remove it mid-run.

// errHermesIncomplete is classified as a missing CLI.
type errHermesIncomplete struct{}

func (errHermesIncomplete) Error() string {
	return "Hermes isn't installed completely; run hermes once"
}
func (errHermesIncomplete) Unwrap() error { return exec.ErrNotFound }

// HermesInstall finds the owner's Hermes checkout and the dependency
// environment (a venv) its install committed, both resolved.
func HermesInstall(owner string) (checkout, generation string, err error) {
	root := filepath.Join(owner, ".hermes")
	checkout, err = filepath.EvalSymlinks(filepath.Join(root, "hermes-agent"))
	if err != nil {
		return "", "", errHermesIncomplete{}
	}
	sum := sha256.Sum256([]byte(checkout))
	state := filepath.Join(root, "installs", hex.EncodeToString(sum[:])[:16])
	b, err := os.ReadFile(filepath.Join(state, "facts.json"))
	if err != nil {
		return "", "", errHermesIncomplete{}
	}
	var facts struct {
		Packages struct {
			Venv struct {
				Environment string `json:"environment"`
			} `json:"venv"`
		} `json:"packages"`
	}
	if json.Unmarshal(b, &facts) != nil || !filepath.IsAbs(facts.Packages.Venv.Environment) {
		return "", "", errHermesIncomplete{}
	}
	generation, err = filepath.EvalSymlinks(facts.Packages.Venv.Environment)
	if err != nil {
		return "", "", errHermesIncomplete{}
	}
	// Exactly one environment of this install, what a guest's sandbox may
	// read: upstream records it as environments/<generation>/venv.
	envs, err := filepath.EvalSymlinks(filepath.Join(state, "environments"))
	if err != nil {
		return "", "", errHermesIncomplete{}
	}
	rel, err := filepath.Rel(envs, generation)
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || rel == "." || !filepath.IsLocal(rel) || len(parts) > 2 || len(parts) == 2 && parts[1] != "venv" {
		return "", "", errHermesIncomplete{}
	}
	if fi, err := os.Stat(filepath.Join(generation, "pyvenv.cfg")); err != nil || !fi.Mode().IsRegular() {
		return "", "", errHermesIncomplete{}
	}
	if _, err := os.Stat(filepath.Join(generation, "bin", "python")); err != nil {
		return "", "", errHermesIncomplete{}
	}
	return checkout, generation, nil
}

// hermesEntry is the argv before Hermes's own arguments: upstream's
// runtime_command on generation's interpreter, which loads hermes_cli.main
// from checkout after bootstrap. A JSON string is a Python string literal.
func hermesEntry(checkout, generation string) (bin string, args []string) {
	root, _ := json.Marshal(checkout)
	code := "import os, sys, runpy; " +
		"os.environ.pop('PYTHONHOME', None); os.environ.pop('PYTHONPATH', None); " +
		"os.environ.pop('VIRTUAL_ENV', None); " +
		"sys.path.insert(0, " + string(root) + "); " +
		"import hermes_bootstrap; " +
		"runpy.run_module('hermes_cli.main', run_name='__main__', alter_sys=True)"
	return filepath.Join(generation, "bin", "python"), []string{"-I", "-c", code}
}
