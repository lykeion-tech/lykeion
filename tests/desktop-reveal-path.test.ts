import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { allowedRevealPath } from '../apps/desktop/src/reveal-path';

let base: string;
let root: string;

beforeEach(() => {
  base = realpathSync(mkdtempSync(path.join(tmpdir(), 'reveal-')));
  root = path.join(base, 'workspaces');
  mkdirSync(path.join(root, 'scope-a'), { recursive: true });
  mkdirSync(path.join(base, 'outside'));
});
afterEach(() => rmSync(base, { recursive: true, force: true }));

describe('allowedRevealPath', () => {
  it('allows a folder inside a root, and the root itself', () => {
    expect(allowedRevealPath(path.join(root, 'scope-a'), [root])).toBe(path.join(root, 'scope-a'));
    expect(allowedRevealPath(root, [root])).toBe(root);
  });

  it('allows names with spaces and unicode', () => {
    const folder = path.join(root, 'Schlaf und Gedächtnis ☾');
    mkdirSync(folder);
    expect(allowedRevealPath(folder, [root])).toBe(folder);
  });

  it('refuses paths outside every root', () => {
    symlinkSync(path.join(base, 'outside'), path.join(root, 'escape'));
    for (const candidate of [
      base,
      path.join(root, '..', 'outside'),
      path.join(root, 'escape'),
      path.join(root, 'missing'),
      '',
      'scope-a',
    ])
      expect(allowedRevealPath(candidate, [root]), candidate).toBeNull();
  });

  it('refuses a sibling whose name starts with the root name', () => {
    mkdirSync(`${root}-other`);
    expect(allowedRevealPath(`${root}-other`, [root])).toBeNull();
  });

  it('ignores roots that do not exist', () => {
    expect(allowedRevealPath(path.join(root, 'scope-a'), [path.join(base, 'gone'), root])).toBe(
      path.join(root, 'scope-a'),
    );
  });
});
