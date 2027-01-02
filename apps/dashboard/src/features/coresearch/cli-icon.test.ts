import { expect, it } from 'vitest';
import { h } from 'vue';
import { cliIconPaths } from '../../../../../packages/cli-icons';
import { createTreeApp, node } from '../../../../../tests/daemon-tree';
import CliIcon from './CliIcon.vue';
import { ownOnlineClis } from './api';
import type { Runtime } from '../../api/types';

function render(cli: string) {
  const root = node('root');
  const app = createTreeApp({ render: () => h(CliIcon, { cli }) });
  app.mount(root);
  const svg = root.children[0];
  const d = svg.children[0].props.d;
  app.unmount();
  return { label: svg.props['aria-label'], d };
}
it.each([
  ['kimi', 'Kimi Code', cliIconPaths.kimi],
  ['grok', 'Grok Build', cliIconPaths.grok],
])('renders the %s icon with its provider name', (cli, label, d) => {
  expect(render(cli)).toEqual({ label, d });
});
it('renders the generic icon named by the raw key for an unknown harness', () => {
  const r = render('future-cli');
  expect(r.label).toBe('future-cli');
  expect(r.d).toBeTruthy();
  expect(Object.values(cliIconPaths)).not.toContain(r.d);
});
it('offers only own online healthy providers', () => {
  const rt = (harness: string, extra = {}) =>
    ({ owner_id: 'me', status: 'online', harness, ...extra }) as Runtime;
  expect(
    ownOnlineClis(
      [rt('kimi'), rt('qwen', { status: 'offline' }), rt('devin', { unhealthy_reason: 'x' }), rt('codex', { owner_id: 'o' })],
      'me',
    ),
  ).toEqual(['kimi']);
});
