// Agent CLIs Lykeion can run. Keys, order and names match the Go registry in
// server/pkg/agent/providers.go (TestProviderKeysMatchTS enforces it).
export type Provider = { key: string; name: string };
export const providers: readonly Provider[] = [
  { key: 'claude', name: 'Claude Code' },
  { key: 'codex', name: 'Codex' },
  { key: 'opencode', name: 'OpenCode' },
  { key: 'kimi', name: 'Kimi Code' },
  { key: 'grok', name: 'Grok Build' },
  { key: 'kiro', name: 'Kiro' },
  { key: 'devin', name: 'Devin' },
  { key: 'qoder', name: 'Qoder' },
  { key: 'hermes', name: 'Hermes' },
  { key: 'copilot', name: 'GitHub Copilot' },
  { key: 'antigravity', name: 'Antigravity' },
  { key: 'qwen', name: 'Qwen Code' },
];
