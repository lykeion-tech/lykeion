package agent

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

var errHermesNotLendable = errors.New("CLI sign-in cannot be lent on a shared machine")

// hermesProviderKeys are the .env variables each Hermes model provider reads:
// its API keys, then its base URL override. Copied from upstream
// NousResearch/hermes-agent hermes_cli/auth.py _REGISTRY_ROWS
// (api_key_env_vars, base_url_env_var) and, for providers registered only as
// plugins, plugins/model-providers/<name>/__init__.py env_vars. Providers
// signed in by OAuth or a cloud SDK (nous, openai-codex, xai-oauth,
// qwen-oauth, minimax-oauth, bedrock, vertex), "custom" and "auto" have no
// key to lend and are absent; so is Anthropic's CLAUDE_CODE_OAUTH_TOKEN, a
// subscription sign-in rather than an API key.
var hermesProviderKeys = map[string][]string{
	"openai-api":            {"OPENAI_API_KEY", "OPENAI_BASE_URL"},
	"lmstudio":              {"LM_API_KEY", "LM_BASE_URL"},
	"zai":                   {"GLM_API_KEY", "ZAI_API_KEY", "Z_AI_API_KEY", "GLM_BASE_URL"},
	"kimi-coding":           {"KIMI_API_KEY", "KIMI_CODING_API_KEY", "KIMI_BASE_URL"},
	"kimi-coding-cn":        {"KIMI_CN_API_KEY"},
	"stepfun":               {"STEPFUN_API_KEY", "STEPFUN_BASE_URL"},
	"arcee":                 {"ARCEEAI_API_KEY", "ARCEE_BASE_URL"},
	"gmi":                   {"GMI_API_KEY", "GMI_BASE_URL"},
	"actual":                {"ACTUAL_API_KEY", "ACTUAL_BASE_URL"},
	"minimax":               {"MINIMAX_API_KEY", "MINIMAX_BASE_URL"},
	"anthropic":             {"ANTHROPIC_API_KEY", "ANTHROPIC_TOKEN", "ANTHROPIC_BASE_URL"},
	"alibaba":               {"DASHSCOPE_API_KEY", "DASHSCOPE_BASE_URL"},
	"alibaba-coding-plan":   {"ALIBABA_CODING_PLAN_API_KEY", "DASHSCOPE_API_KEY", "ALIBABA_CODING_PLAN_BASE_URL"},
	"minimax-cn":            {"MINIMAX_CN_API_KEY", "MINIMAX_CN_BASE_URL"},
	"deepseek":              {"DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL"},
	"xai":                   {"XAI_API_KEY", "XAI_BASE_URL"},
	"nvidia":                {"NVIDIA_API_KEY", "NVIDIA_BASE_URL"},
	"ai-gateway":            {"AI_GATEWAY_API_KEY", "AI_GATEWAY_BASE_URL"},
	"opencode-zen":          {"OPENCODE_ZEN_API_KEY", "OPENCODE_ZEN_BASE_URL"},
	"opencode-go":           {"OPENCODE_GO_API_KEY", "OPENCODE_GO_BASE_URL"},
	"kilocode":              {"KILOCODE_API_KEY", "KILOCODE_BASE_URL"},
	"huggingface":           {"HF_TOKEN", "HF_BASE_URL"},
	"xiaomi":                {"XIAOMI_API_KEY", "XIAOMI_BASE_URL"},
	"tencent-tokenhub":      {"TOKENHUB_API_KEY", "TOKENHUB_BASE_URL"},
	"tencent-tokenplan":     {"TOKENPLAN_API_KEY", "TOKENPLAN_BASE_URL"},
	"ollama-cloud":          {"OLLAMA_API_KEY", "OLLAMA_BASE_URL"},
	"azure-foundry":         {"AZURE_FOUNDRY_API_KEY", "AZURE_FOUNDRY_BASE_URL"},
	"openrouter":            {"OPENROUTER_API_KEY"},
	"commandcode":           {"COMMANDCODE_API_KEY", "COMMANDCODE_BASE_URL"},
	"commandcode-anthropic": {"COMMANDCODE_API_KEY", "COMMANDCODE_ANTHROPIC_BASE_URL"},
	"deepinfra":             {"DEEPINFRA_API_KEY", "DEEPINFRA_BASE_URL"},
	"fireworks":             {"FIREWORKS_API_KEY"},
	"meta-ai":               {"MODEL_API_KEY", "META_API_KEY", "META_MODEL_API_KEY", "META_BASE_URL"},
	"nebius-token-factory":  {"NEBIUS_API_KEY", "NEBIUS_TOKEN_FACTORY_API_KEY", "NEBIUS_BASE_URL"},
	"novita":                {"NOVITA_API_KEY", "NOVITA_BASE_URL"},
	"router":                {"RAMP_ROUTER_API_KEY", "ROUTER_API_KEY", "RAMP_ROUTER_BASE_URL"},
	"upstage":               {"UPSTAGE_API_KEY", "UPSTAGE_BASE_URL"},
}

// stageHermesGuest lends a guest only what the owner's Hermes needs to reach
// its model: <home>/.hermes/config.yaml with the model section's provider,
// model name and base URL, and <home>/.hermes/.env with that provider's
// variables. Nothing is written when the provider has no key in .env.
func stageHermesGuest(ownerRoot, home string) error {
	b, err := readRegular(filepath.Join(ownerRoot, "config.yaml"))
	if err != nil {
		return err
	}
	var config struct {
		Model map[string]any `yaml:"model"`
	}
	if err := yaml.Unmarshal(b, &config); err != nil {
		return fmt.Errorf("Hermes config.yaml: %w", err)
	}
	provider, _ := config.Model["provider"].(string)
	keys := hermesProviderKeys[strings.ToLower(strings.TrimSpace(provider))]
	if len(keys) == 0 {
		return errHermesNotLendable
	}
	model := map[string]any{}
	for _, k := range []string{"provider", "default", "model", "base_url"} {
		if v, ok := config.Model[k]; ok {
			model[k] = v
		}
	}
	trimmed, err := yaml.Marshal(map[string]any{"model": model})
	if err != nil {
		return err
	}
	b, err = readRegular(filepath.Join(ownerRoot, ".env"))
	if err != nil {
		return err
	}
	env, signed := hermesEnv(b, keys)
	if !signed {
		return errHermesNotLendable
	}
	dir := filepath.Join(home, ".hermes")
	if err := PrepareCLIStateDir(home, dir); err != nil {
		return err
	}
	if err := writePrivate(filepath.Join(dir, "config.yaml"), trimmed); err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, ".env"), []byte(env))
}

// hermesEnv keeps the KEY=value lines of a .env whose key is in keys, the
// last one of each winning as in dotenv, in keys' order. Comments, blank
// lines and an "export " prefix are understood. signed says a key other
// than a base URL was found.
// ponytail: line-wise; a quoted value spanning lines is not carried.
func hermesEnv(b []byte, keys []string) (env string, signed bool) {
	found := map[string]string{}
	for line := range bytes.Lines(b) {
		s := strings.TrimSpace(string(line))
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(s, "export "), "=")
		if k = strings.TrimSpace(k); ok {
			found[k] = strings.TrimSpace(v)
		}
	}
	var out strings.Builder
	for _, k := range keys {
		if v, ok := found[k]; ok && v != "" {
			out.WriteString(k + "=" + v + "\n")
			signed = signed || !strings.HasSuffix(k, "_BASE_URL")
		}
	}
	return out.String(), signed
}
