import { expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import StudyHandIn from './StudyHandIn.vue';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';

vi.mock('../studies/StudyFileThumbnail.vue', () => ({
  default: { template: '<span class="thumbnail" />' },
}));
vi.mock('../../ui/lazy-recorded-markdown', () => ({
  lazyRecordedMarkdown: () => ({ template: '<span />' }),
}));

it('opens the saved output belonging to this run', async () => {
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity, retry: false } },
  });
  client.setQueryData(
    [...keys.recordsAll('w', 'c'), 'kind', 'output'],
    [
      {
        id: 'old',
        key: 'old-key',
        agent_run_id: 'other',
        body: { name: 'result.csv', size_bytes: 3 },
      },
      { id: 'new', key: 'new-key', agent_run_id: 'r', body: { name: 'result.csv', size_bytes: 3 } },
    ],
  );
  const open = vi.fn();
  const root = node('root');
  const app = createTreeApp({
    render: () =>
      h(StudyHandIn, {
        cardId: 'c',
        runId: 'r',
        role: 'agent',
        column: 'experimentation',
        handIn: { answer: 'Done', outputs: ['result.csv'] },
        onOpenOutput: open,
      }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  await nextTick();
  const button = all(root).find((n) => n.tag === 'button' && textOf(n).includes('result.csv'))!;
  expect(all(button).some((n) => n.props.class === 'thumbnail')).toBe(true);
  (button.props.onClick as () => void)();
  expect(open).toHaveBeenCalledWith('new-key');
  app.unmount();
  client.clear();
  workspaceId.value = '';
});

it('leaves the question for the researcher out of the run report', async () => {
  const client = new QueryClient();
  const root = node('root');
  const app = createTreeApp({
    render: () =>
      h(StudyHandIn, {
        role: 'leader',
        column: 'grounding',
        handIn: {
          answer: 'No topic given.',
          status: 'ask',
          decision: { title: 'What research question?', options: [{ id: 'give_topic' }] },
          reason: 'A topic is needed.',
        },
      }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  await nextTick();
  const text = textOf(root);
  expect(text).toContain('A topic is needed.');
  expect(text).not.toContain('What research question?');
  expect(text).not.toContain('give_topic');
  app.unmount();
  client.clear();
});

it.each(['keyed', 'keyless'])(
  'shows the accepted measure beside an exact value with %s review',
  async (mode) => {
    workspaceId.value = 'w';
    const client = new QueryClient({
      defaultOptions: { queries: { staleTime: Infinity, retry: false } },
    });
    const measure = { id: 'difference', name: 'Mean difference', unit: 'seconds' };
    const accepted = { key: 'h1', kind: 'hypothesis', status: 'unclear', carried: true };
    const rejected = { key: 'h2', kind: 'hypothesis', status: 'fail' };
    const withdrawn = { key: 'h4', kind: 'hypothesis', status: 'pass' };
    const items = [accepted, rejected, withdrawn];
    const key = (kind: string) => [...keys.recordsAll('w', 'c'), 'kind', kind];
    client.setQueryData(key('hypothesis'), [
      {
        key: 'h1',
        board_column: 'hypotheses',
        role: 'leader',
        body: { text: 'Accepted', measure },
      },
      {
        key: 'h2',
        board_column: 'hypotheses',
        role: 'leader',
        body: {
          text: 'Rejected',
          measure: { id: 'rejected', name: 'Rejected amount', unit: 'metres' },
        },
      },
      {
        key: 'h3',
        board_column: 'hypotheses',
        role: 'leader',
        body: {
          text: 'Accepted',
          measure: { id: 'difference', name: 'Edited difference', unit: 'metres' },
        },
      },
      {
        key: 'h4',
        board_column: 'hypotheses',
        role: 'leader',
        body: {
          text: 'Withdrawn',
          measure: { id: 'withdrawn', name: 'Withdrawn amount', unit: 'metres' },
        },
      },
    ]);
    client.setQueryData(key('withdrawn'), [{ board_column: 'hypotheses', body: { item: 'h4' } }]);
    client.setQueryData(
      [...keys.recordsAll('w', 'c'), 'review'],
      [
        {
          column: 'hypotheses',
          attempts: mode === 'keyed' ? [{ round: 1, decision: 'carry', items }] : [],
        },
      ],
    );
    client.setQueryData(key('outcome'), [
      {
        board_column: 'hypotheses',
        round: 1,
        role: 'server',
        body:
          mode === 'keyed'
            ? { verdict: 'carry' }
            : { verdict: 'approved_by_owner', decision_id: 'chosen' },
      },
    ]);
    client.setQueryData(
      key('server_checks'),
      mode === 'keyed'
        ? []
        : [
            {
              board_column: 'hypotheses',
              round: 1,
              role: 'server',
              body: {
                complete: true,
                approval_decision: 'chosen',
                checks: { items },
              },
            },
          ],
    );
    const root = node('root');
    const app = createTreeApp({
      render: () =>
        h(StudyHandIn, {
          cardId: 'c',
          runId: 'r',
          role: 'agent',
          column: 'experimentation',
          handIn: {
            answer: 'Done',
            values: [
              {
                name: 'treated',
                value: '0.0150',
                field: '/difference/value',
                measure: 'difference',
              },
              { name: 'legacy', value: '1.23' },
              { name: 'unknown', value: '4', field: '/rejected', measure: 'rejected' },
              { name: 'withdrawn', value: '5', field: '/withdrawn', measure: 'withdrawn' },
            ],
          },
        }),
    });
    app.use(VueQueryPlugin, { queryClient: client });
    app.mount(root);
    await nextTick();
    expect(textOf(root)).toContain('Mean difference: 0.0150 seconds');
    expect(textOf(root)).toContain('/difference/value');
    expect(textOf(root)).toContain('value: 1.23');
    expect(textOf(root)).not.toContain('Rejected amount');
    expect(textOf(root)).not.toContain('Edited difference');
    expect(textOf(root)).not.toContain('Withdrawn amount');
    app.unmount();
    client.clear();
    workspaceId.value = '';
  },
);

it('links a recorded source and shows the finding above the summary', async () => {
  const client = new QueryClient();
  const root = node('root');
  const app = createTreeApp({
    render: () =>
      h(StudyHandIn, {
        role: 'leader',
        column: 'grounding',
        handIn: {
          answer: 'Done',
          finding: 'The finding.',
          papers: [{ id: 'pmid:1', why: 'w' }],
        },
      }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  await nextTick();
  const link = all(root).find((n) => n.tag === 'a')!;
  expect(link.props.href).toBe('https://pubmed.ncbi.nlm.nih.gov/1/');
  expect(link.props.target).toBe('_blank');
  expect(link.props['aria-label']).toBe('pmid:1, PubMed, opens in a new tab');
  const text = textOf(root);
  expect(text.indexOf('The finding.')).toBeGreaterThan(-1);
  expect(text.indexOf('The finding.')).toBeLessThan(text.indexOf('Summary'));
  app.unmount();
  client.clear();
});
