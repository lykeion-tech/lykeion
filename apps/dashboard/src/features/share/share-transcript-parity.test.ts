import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import type { RunMessage } from '../../api/types';
import type { ShareEntry } from './api';
import { runEntries } from './run-text';
import { toolStepTitle } from '../runs/tool-step-title';

// The Go server's share.RunEntries reads the same fixture: the two must agree.
const fixture: {
  cases: {
    name: string;
    joinChunks: boolean;
    attempt: number;
    messages: Omit<RunMessage, 'agent_run_id' | 'created_at'>[];
    want: ShareEntry[];
  }[];
  titles: { tool: string; input: Record<string, unknown>; want: string }[];
} = JSON.parse(readFileSync('server/internal/handler/testdata/share-transcript.json', 'utf8'));

describe('shared run text matches the server', () => {
  it.each(fixture.cases.map((c) => [c.name, c] as const))('%s', (_, c) => {
    const messages = c.messages.map((m) => ({ ...m, agent_run_id: 'run', created_at: '' }));
    expect(runEntries(messages, c.attempt, c.joinChunks)).toEqual(c.want);
  });
});

describe('tool step titles match the server', () => {
  it.each(fixture.titles.map((c) => [c.tool, c] as const))('%s', (_, c) => {
    expect(toolStepTitle(c.tool, c.input)).toBe(c.want);
  });
});
