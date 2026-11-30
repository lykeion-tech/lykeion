import { describe, expect, it } from 'vitest';
import { shouldAutoBuild } from './auto-build';
import type { Build } from '../types';

const build = (status: string) => ({ status }) as Build;

describe('compiling a paper when it opens', () => {
  it('compiles a paper that was never built', () => {
    expect(shouldAutoBuild(undefined, false)).toBe(true);
  });
  it('compiles again after a finished or failed build', () => {
    for (const status of ['ok', 'failed', 'aborted'])
      expect(shouldAutoBuild(build(status), false)).toBe(true);
  });
  it('leaves a build that is already queued or running alone', () => {
    expect(shouldAutoBuild(build('queued'), false)).toBe(false);
    expect(shouldAutoBuild(build('running'), false)).toBe(false);
  });
  it('never compiles an archived paper', () => {
    expect(shouldAutoBuild(undefined, true)).toBe(false);
  });
});
