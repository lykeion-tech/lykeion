import { expect, it } from 'vitest';
import { backendLabel, backends, reportedBackends } from './backends';

it('labels registry providers and shows unknown keys raw', () => {
  expect(backendLabel('kimi')).toBe('Kimi Code');
  expect(backendLabel('future-cli')).toBe('future-cli');
});
it('lists only reported providers in registry order, keeping the saved one', () => {
  expect(reportedBackends(['qwen', 'codex']).map((b) => b.id)).toEqual(['codex', 'qwen']);
  expect(reportedBackends(['codex'], 'kimi').map((b) => b.id)).toEqual(['codex', 'kimi']);
  expect(reportedBackends([])).toEqual(backends);
});
