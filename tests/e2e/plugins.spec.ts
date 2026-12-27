import { expect, test, type Page, type Route } from './test';

type Plugin = Record<string, unknown>;
async function stubPlugins(page: Page, plugins: Plugin[], googleConfigured = true) {
  await page.route('**/api/plugins', (route: Route) =>
    route.fulfill({ json: { google_configured: googleConfigured, plugins } }),
  );
}
const rows = (page: Page) => page.locator('.app-row[data-app]');

test('Plugins is the first item under Connections and lists the 13 research apps', async ({
  page,
}) => {
  await stubPlugins(page, [{ slug: 'notion', status: 'connected', revision: 1 }]);
  await page.goto('/#/settings/plugins');
  await expect(page.getByRole('heading', { name: 'Plugins', exact: true })).toBeVisible();
  const connections = page
    .getByRole('navigation', { name: 'Settings' })
    .locator('section', { hasText: 'Connections' });
  await expect(connections.getByRole('button')).toHaveText(['Plugins', 'Communication', 'Code']);
  await expect(rows(page)).toHaveCount(13);
  await expect(page.locator('.app-row[data-app="slack"], .app-row[data-app="github"]')).toHaveCount(
    0,
  );
  await expect(rows(page).first()).toContainText('Notion');
  await expect(page.locator('.app-row[data-app="notion"]')).toContainText('Connected');
  await expect(page.locator('.app-row[data-app="overleaf"]')).toContainText('Not connected');
  // Nothing sits between the heading and the list but the toolbar.
  await expect(page.locator('.settings-heading p, .settings-heading .scope-badge')).toHaveCount(0);
});

test('a plugin page is as wide as the list', async ({ page }) => {
  await stubPlugins(page, []);
  await page.goto('/#/settings/plugins');
  const list = (await page.locator('.plugins').boundingBox())!;
  await page.getByRole('link', { name: 'Connect Notion' }).click();
  const detail = page.locator('.plugin[data-app="notion"]');
  await expect(detail).toBeVisible();
  const box = (await detail.boundingBox())!;
  expect([box.x, box.width]).toEqual([list.x, list.width]);
});

test('search and category are kept in the address', async ({ page }) => {
  await stubPlugins(page, []);
  await page.goto('/#/settings/plugins');
  await page.getByRole('searchbox', { name: 'Search plugins' }).fill('zotero');
  await expect(rows(page)).toHaveCount(1);
  await expect(page).toHaveURL(/q=zotero/);
  await page.reload();
  await expect(rows(page)).toHaveCount(1);
  await page.getByRole('searchbox', { name: 'Search plugins' }).fill('zzzz');
  await expect(page.getByText('No apps match “zzzz”.')).toBeVisible();
  await page.getByRole('searchbox', { name: 'Search plugins' }).fill('');
  await page
    .getByRole('group', { name: 'Category' })
    .getByRole('button', { name: 'Storage', exact: true })
    .click();
  await expect(page).toHaveURL(/category=storage/);
});

test('connecting Notion goes to the vendor and returns with a confirmation', async ({
  page,
  baseURL,
}) => {
  await stubPlugins(page, []);
  // The dashboard only leaves for an https authorize URL; the stub vendor sends the browser back.
  await page.route('**/api/plugins/notion/oauth/start', (route: Route) =>
    route.fulfill({ json: { authorize_url: 'https://vendor.test/authorize' } }),
  );
  await page.route('https://vendor.test/**', (route: Route) =>
    route.fulfill({
      status: 302,
      headers: { location: `${baseURL}/#/settings/connections/plugins/notion?connected=1` },
    }),
  );
  await page.goto('/#/settings/plugins');
  await page.getByRole('link', { name: 'Connect Notion' }).click();
  await expect(page).toHaveURL(/#\/settings\/connections\/plugins\/notion$/);
  await page.getByRole('button', { name: 'Connect Notion' }).click();
  await expect(page.getByText('Notion connected.')).toBeVisible();
  await expect(page).not.toHaveURL(/connected=1/);
});

test('a failed sign-in explains itself on the plugin page', async ({ page }) => {
  await stubPlugins(page, []);
  await page.goto('/#/settings/connections/plugins/notion?error=token_exchange_failed');
  await expect(page.getByRole('alert')).toHaveText(
    'Notion did not complete the sign-in. Try again.',
  );
});

test('Google plugins show Not configured on the list page and are disabled when unconfigured', async ({
  page,
}) => {
  await stubPlugins(page, [], false);
  await page.goto('/#/settings/plugins');
  for (const slug of ['google-drive', 'google-docs', 'google-calendar']) {
    const r = page.locator(`.app-row[data-app="${slug}"]`);
    await expect(r).toContainText('Not configured');
    await expect(r.getByRole('button')).toBeDisabled();
  }
  await page.goto('/#/settings/connections/plugins/google-drive');
  await expect(page.getByRole('button', { name: 'Connect Google Drive' })).toBeDisabled();
  await expect(page.getByText('This server has no Google sign-in app configured.')).toBeVisible();
});

test('connecting a Google plugin prompts links to the remaining unconnected Google plugins', async ({
  page,
}) => {
  await stubPlugins(page, [{ slug: 'google-drive', status: 'connected', revision: 1 }]);
  await page.goto('/#/settings/connections/plugins/google-drive?connected=1');
  await expect(page.getByText('Connect other Google apps:')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Connect Google Docs' })).toHaveAttribute(
    'href',
    /#\/settings\/connections\/plugins\/google-docs$/,
  );
  await expect(page.getByRole('link', { name: 'Connect Google Calendar' })).toHaveAttribute(
    'href',
    /#\/settings\/connections\/plugins\/google-calendar$/,
  );
});

test('an owner disconnects behind a confirmation', async ({ page }) => {
  await stubPlugins(page, [
    { slug: 'notion', status: 'connected', revision: 4, auth_kind: 'oauth' },
  ]);
  let deleted = '';
  await page.route('**/api/plugins/notion?revision=4', (route: Route) => {
    deleted = route.request().method();
    return route.fulfill({ status: 204 });
  });
  await page.goto('/#/settings/connections/plugins/notion');
  await page.getByRole('button', { name: 'Disconnect', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText(
    'Studies stop using it immediately and the stored credentials are deleted.',
  );
  await dialog.getByRole('button', { name: 'Disconnect', exact: true }).click();
  await expect.poll(() => deleted).toBe('DELETE');
});

test('Overleaf is a guide, never connected', async ({ page }) => {
  await stubPlugins(page, [{ slug: 'overleaf', status: 'connected' }]);
  await page.goto('/#/settings/connections/plugins/overleaf');
  await expect(page.getByText('Set up in your own agent CLI')).toBeVisible();
  await expect(page.getByText('Not connected')).toBeVisible();
  await expect(page.getByText('Workspace availability')).toHaveCount(0);
});

test('Slack, GitHub and unknown slugs leave the Plugins route', async ({ page }) => {
  await stubPlugins(page, []);
  await page.goto('/#/settings/connections/plugins/slack');
  await expect(page).toHaveURL(/#\/settings\?tab=communication/);
  await page.goto('/#/settings/connections/plugins/github');
  await expect(page).toHaveURL(/#\/settings\?tab=code/);
  await page.goto('/#/settings/connections/plugins/nope');
  await expect(page).toHaveURL(/#\/settings\?tab=plugins/);
});

test('Connectors does not list a server that a plugin manages', async ({ page }) => {
  await page.route('**/api/mcp-servers', (route: Route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    return route.fulfill({
      json: [
        {
          id: 'm1',
          name: 'my-connector',
          transport: 'url',
          headers: {},
          policy_enabled: true,
          policy_revision: 1,
          revision: 1,
        },
        {
          id: 'm2',
          name: 'Notion',
          transport: 'url',
          headers: {},
          plugin_slug: 'notion',
          policy_enabled: true,
          policy_revision: 1,
          revision: 1,
        },
      ],
    });
  });
  await page.goto('/#/settings/connectors');
  await expect(page.getByRole('button', { name: 'my-connector', exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Notion', exact: true })).toHaveCount(0);
});
