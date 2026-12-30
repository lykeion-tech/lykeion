import { expect, test } from './test';
import {
  chooseCompact,
  chosenModelShows,
  labPack,
  labTeam,
  labWorkspace,
  openWeightModels,
  playOpenCode,
} from './lab';

const artifacts = '.superpowers/sdd/2026-10-15-ui1-frontend-wiring/task-14-artifacts';
const shots = 'test-results/teams-scoring';

async function cardsNamed(page: import('@playwright/test').Page, question: string) {
  const res = await page.request.get('/api/cards', {
    headers: { 'X-Workspace-ID': await labWorkspace(page.request) },
  });
  return (
    (await res.json()) as {
      id: string;
      question: string;
      title: string;
      deadline: string | null;
    }[]
  ).filter((c) => c.question === question);
}

test.describe('new study', () => {
  test('Team set choices use a compact keyboard-accessible list', async ({ page }) => {
    await labTeam(page.request, await labWorkspace(page.request));
    await page.goto('/#/studies');
    await page.getByRole('button', { name: 'New', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'New study' });
    await dialog.getByRole('button', { name: 'Assignees' }).click();
    await dialog.getByRole('menuitem', { name: 'New set…' }).click();
    const control = dialog.getByRole('combobox', { name: 'Grounding Team' });
    await control.click();
    const list = dialog.getByRole('listbox', { name: 'Grounding Team' });
    await expect(list.getByRole('option', { name: 'Built-in Team' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect((await list.boundingBox())!.width).toBeLessThanOrEqual(240);
    await list.getByRole('option', { name: 'ui-demo', exact: true }).click();
    await expect(control).toContainText('ui-demo');
    await control.click();
    await page.keyboard.press('Escape');
    await expect(list).toHaveCount(0);
    await expect(control).toBeFocused();
  });

  test('picker menus use the calendar background in both themes', async ({ page }) => {
    for (const palette of ['ash', 'midnight']) {
      await page.goto('/#/studies');
      await page.evaluate(
        (theme) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme })),
        palette,
      );
      await page.reload();
      await page.getByRole('button', { name: 'New', exact: true }).click();
      const dialog = page.getByRole('dialog', { name: 'New study' });
      await dialog.getByRole('button', { name: 'More study properties' }).click();
      await dialog.getByRole('menuitem', { name: /Set due date/ }).click();
      const calendar = dialog.getByRole('dialog', { name: 'Choose due date' });
      const color = await calendar.evaluate((element) => getComputedStyle(element).backgroundColor);
      await dialog.getByRole('button', { name: 'No project' }).click();
      const projects = dialog.getByRole('menu', { name: 'Choose project' });
      expect(await projects.evaluate((element) => getComputedStyle(element).backgroundColor)).toBe(
        color,
      );
      await dialog.getByRole('button', { name: 'No project' }).click();
      await dialog.getByRole('button', { name: 'Assignees' }).click();
      const assignees = dialog.getByRole('menu');
      expect(await assignees.evaluate((element) => getComputedStyle(element).backgroundColor)).toBe(
        color,
      );
    }
  });

  test('creating a study, then the duplicate check refuses a second', async ({ page }) => {
    const question = `Do dedifferentiated beta cells re-express ALDH1A3 in T2D? ${Date.now()}`;
    await page.goto('/#/studies');
    await page.getByRole('button', { name: 'New', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'New study' });
    await expect(dialog.getByText('Beta-cell lab')).toBeVisible();
    await dialog
      .getByRole('textbox', { name: 'Study title' })
      .fill('Beta-cell ALDH1A3 in type 2 diabetes');
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);

    await dialog.getByRole('button', { name: 'More study properties' }).click();
    await dialog.getByRole('menuitem', { name: /Set due date/ }).click();
    const chosen = page.locator('.composer-calendar [aria-current="date"]');
    const day = await chosen.getAttribute('data-date');
    await chosen.click();
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /^All built-in Teams/ }).click();
    await page.screenshot({ path: `${artifacts}/new-study.png`, fullPage: true });
    await dialog.getByRole('textbox', { name: 'Describe your study' }).press('ControlOrMeta+Enter');
    await expect(dialog).toHaveCount(0);
    let found = await cardsNamed(page, question);
    expect(found).toHaveLength(1);
    expect(found[0]!.title).toBe('Beta-cell ALDH1A3 in type 2 diabetes');
    const endOfDay = await page.evaluate(
      (value) => new Date(`${value}T23:59:59`).toISOString(),
      day,
    );
    expect(Date.parse(found[0]!.deadline!)).toBe(Date.parse(endOfDay));

    await page.getByRole('button', { name: 'New', exact: true }).click();
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /^All built-in Teams/ }).click();

    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog.getByRole('status')).toContainText('An active study already asks this');
    await expect(dialog.getByRole('textbox', { name: 'Describe your study' })).toHaveValue(
      question,
    );
    await page.screenshot({ path: `${artifacts}/duplicate-warning.png`, fullPage: true });
    await expect(dialog.getByRole('button', { name: /Follows from/ })).toHaveCount(0);
    found = await cardsNamed(page, question);
    expect(found).toHaveLength(1);
  });

  test('switching modes preserves each draft', async ({ page }) => {
    const agent = await soloAgent(page);
    await page.goto('/#/studies');
    await page.keyboard.press('c');
    const dialog = page.getByRole('dialog', { name: 'New study' });
    await dialog.getByRole('textbox', { name: 'Study title' }).fill('Manual title');
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill('Manual question');
    await expect(dialog.getByRole('button', { name: 'Switch to Agent' })).toBeDisabled();
    await dialog.getByRole('button', { name: 'Assignees' }).click();
    await dialog.getByRole('menuitem', { name: new RegExp(agent.name) }).click();
    await dialog.getByRole('button', { name: 'Switch to Agent' }).click();
    await expect(dialog.getByText('Create with agent')).toBeVisible();
    await expect(dialog.getByLabel(`Created by agent: ${agent.name}`)).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Created by agent' })).toHaveCount(0);
    await dialog
      .getByRole('textbox', { name: 'Describe the study for the agent' })
      .fill('Agent request');
    await dialog.getByRole('button', { name: 'Switch to Manual' }).click();
    await expect(dialog.getByRole('textbox', { name: 'Study title' })).toHaveValue('Manual title');
    await expect(dialog.getByRole('textbox', { name: 'Describe your study' })).toHaveValue(
      'Manual question',
    );
    await dialog.getByRole('button', { name: 'Switch to Agent' }).click();
    await expect(
      dialog.getByRole('textbox', { name: 'Describe the study for the agent' }),
    ).toHaveValue('Agent request');
  });

  // Adds a demo Team built for a stage to the lab person and returns its id.
  async function stageTeam(page: import('@playwright/test').Page, name: string, stage: string) {
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const pack = await labPack(page.request, name, headers['X-Workspace-ID'], { stage });
    expect((await page.request.post(`/api/teams/${pack.id}/add`, { headers })).status()).toBe(200);
    return pack.id;
  }
  async function studyOf(page: import('@playwright/test').Page, question: string) {
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const list = (await (await page.request.get('/api/cards', { headers })).json()) as {
      id: string;
      question: string;
    }[];
    const id = list.find((c) => c.question === question)?.id;
    expect(id).toBeTruthy();
    return (await (await page.request.get(`/api/cards/${id}`, { headers })).json()) as {
      scope_from: string;
      scope_to: string;
      assignee_type: string | null;
      assignee_id: string | null;
      teams: Record<string, { pack_id: string }>;
    };
  }
  async function composer(page: import('@playwright/test').Page) {
    await page.goto('/#/studies');
    await page.getByRole('button', { name: 'New', exact: true }).click();
    return page.getByRole('dialog', { name: 'New study' });
  }
  // The pill stays open for To-do, but an assignee that fixes the stage locks every stage in it.
  async function expectFixedStages(dialog: import('@playwright/test').Locator, name: string) {
    const pill = dialog.getByRole('button', { name, exact: true });
    await pill.click();
    const menu = dialog.getByRole('menu', { name: 'Study stages' });
    await expect(menu.getByRole('menuitemcheckbox', { name: 'To-do', exact: true })).toBeEnabled();
    const options = menu.getByRole('menuitemcheckbox').and(menu.locator(':disabled'));
    await expect(options).toHaveCount(4);
    await pill.click();
    await expect(menu).toHaveCount(0);
  }

  test('assigning one Team makes a single-stage study', async ({ page }) => {
    const hyp = await stageTeam(page, 'ui-hyp', 'hypotheses');
    const question = `One Team, one stage ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /^ui-hyp .*Built for/ }).click();
    await expect(dialog.getByRole('button', { name: 'Assignee: ui-hyp' })).toBeVisible();
    await expectFixedStages(dialog, 'Stages: Hypotheses');
    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog).toHaveCount(0);
    const study = await studyOf(page, question);
    expect([study.scope_from, study.scope_to]).toEqual(['hypotheses', 'hypotheses']);
    expect(study.assignee_type).toBe('team');
    expect(study.teams.hypotheses!.pack_id).toBe(hyp);
  });

  test('a Team set prefills from the last end-to-end study', async ({ page }) => {
    const ground = await labTeam(page.request, await labWorkspace(page.request));
    const hyp = await stageTeam(page, 'ui-hyp', 'hypotheses');
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const earlier = await page.request.post('/api/cards', {
      headers,
      data: {
        question: `The earlier set study ${Date.now()}`,
        assignee: { type: 'team', teams: { grounding: ground, hypotheses: hyp } },
        scope: { from: 'grounding', to: 'validation' },
      },
    });
    expect(earlier.status()).toBe(201);
    const question = `The set again ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);

    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /Your last set/ }).click();
    await expect(dialog.getByRole('button', { name: 'Assignee: Your Team set' })).toBeVisible();
    await expectFixedStages(dialog, 'Stages: Grounding → Validation');
    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog).toHaveCount(0);
    const study = await studyOf(page, question);
    expect([study.scope_from, study.scope_to]).toEqual(['grounding', 'validation']);
    expect(study.assignee_id).toBeNull();
    expect(study.teams.grounding!.pack_id).toBe(ground);
    expect(study.teams.hypotheses!.pack_id).toBe(hyp);
  });

  test('built-in Teams with a Grounding → Hypotheses range', async ({ page }) => {
    const question = `Built-in Teams, two stages ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /^All built-in Teams/ }).click();
    await dialog.getByRole('button', { name: 'Stages', exact: true }).click();
    await page.screenshot({ path: `${shots}/stages-pill.png` });
    const menu = dialog.getByRole('menu', { name: 'Study stages' });
    await menu.getByRole('menuitemcheckbox', { name: 'Grounding' }).click();
    await menu.getByRole('menuitemcheckbox', { name: 'Hypotheses' }).click();
    await expect(
      dialog.getByRole('button', { name: 'Stages: Grounding → Hypotheses' }),
    ).toBeVisible();

    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog).toHaveCount(0);
    const study = (await studyOf(page, question)) as Awaited<ReturnType<typeof studyOf>> & {
      teams: Record<string, { name: string }>;
    };
    expect([study.scope_from, study.scope_to]).toEqual(['grounding', 'hypotheses']);
    expect(study.assignee_id).toBeNull();
    expect(Object.keys(study.teams).sort()).toEqual(['grounding', 'hypotheses']);
    expect(study.teams.grounding!.name).toBe('Grounding Team');
    expect(study.teams.hypotheses!.name).toBe('Hypotheses Team');
  });

  test('a Team without a stage label asks for its column', async ({ page }) => {
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const id = await stageTeam(page, 'ui-nostage', '');
    const question = `A Team with no label ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    const item = dialog.getByRole('menuitem', { name: /^ui-nostage/ });
    await expect(item).not.toContainText('Built for');
    await item.click();
    await expect(dialog.getByRole('button', { name: /Create study/ })).toBeDisabled();
    await dialog.getByRole('button', { name: 'Stages: choose a stage' }).click();
    await dialog
      .getByRole('menu', { name: 'Study stages' })
      .getByRole('menuitemcheckbox', { name: 'Validation' })
      .click();
    await expectFixedStages(dialog, 'Stages: Validation');
    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog).toHaveCount(0);
    const study = await studyOf(page, question);
    expect([study.scope_from, study.scope_to]).toEqual(['validation', 'validation']);
    expect(study.teams.validation!.pack_id).toBe(id);
    void headers;
  });

  test('a last set with a Team no longer added says so', async ({ page }) => {
    const ws = await labWorkspace(page.request);
    const headers = { 'X-Workspace-ID': ws };
    const ground = await labTeam(page.request, ws);
    const hyp = await stageTeam(page, 'ui-hyp', 'hypotheses');
    const made = await page.request.post('/api/cards', {
      headers,
      data: {
        question: `A set study ${Date.now()}`,
        assignee: { type: 'team', teams: { grounding: ground, hypotheses: hyp } },
        scope: { from: 'grounding', to: 'validation' },
      },
    });
    expect(made.status()).toBe(201);
    const dialog = await composer(page);
    await dialog
      .getByRole('textbox', { name: 'Describe your study' })
      .fill(`Refused set ${Date.now()}`);

    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /Your last set/ }).click();
    await page.route('**/api/cards', (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({
            status: 400,
            contentType: 'application/json',
            body: JSON.stringify({ error: 'add this Team to your workspace first' }),
          })
        : route.fallback(),
    );
    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog.getByRole('alert')).toHaveText(
      "A Team in your last set isn't in your workspace any more",
    );
  });

  test('with no Team picked the built-in Teams start the study', async ({ page }) => {
    const dialog = await composer(page);
    await expect(dialog.getByRole('button', { name: 'Assignees' })).toBeVisible();
    await expect(dialog.getByRole('textbox', { name: 'Describe your study' })).toHaveAttribute(
      'placeholder',
      'Describe what you want to do, in your own words',
    );
    await expect(dialog.getByRole('button', { name: 'Stages', exact: true })).toBeEnabled();
  });

  test('the picker lists Teams and Team sets', async ({ page }) => {
    await labTeam(page.request, await labWorkspace(page.request));
    await stageTeam(page, 'ui-hyp', 'hypotheses');
    const dialog = await composer(page);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    const menu = dialog.getByRole('menu');
    await expect(menu.getByText('Custom Teams', { exact: true })).toBeVisible();
    await expect(
      menu.getByRole('menuitem', { name: /^ui-demo .*Built for Grounding/ }),
    ).toBeVisible();
    await expect(
      menu.getByRole('menuitem', { name: /^ui-hyp .*Built for Hypotheses/ }),
    ).toBeVisible();
    await expect(menu.getByText('Team sets', { exact: true })).toBeVisible();
    await menu.getByText('Team sets', { exact: true }).scrollIntoViewIfNeeded();
    await page.screenshot({ path: `${shots}/assign-picker.png` });
    await menu.getByRole('menuitem', { name: 'New set…' }).click();
    await chooseCompact(page, 'Grounding Team', 'ui-demo');
    await chooseCompact(page, 'Hypotheses Team', 'ui-hyp');
    await expect(dialog.getByRole('combobox', { name: 'Agent for the other stages' })).toHaveCount(
      0,
    );
    await expect(dialog.getByRole('button', { name: 'Use this set' })).toBeEnabled();
    await page.screenshot({ path: `${shots}/team-set-editor.png` });
  });

  test('a New set with one Team runs end to end, built-in Teams on the rest', async ({ page }) => {
    const hyp = await stageTeam(page, 'ui-hyp', 'hypotheses');
    const question = `A set of one ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);

    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: 'New set…' }).click();
    await chooseCompact(page, 'Hypotheses Team', 'ui-hyp');
    await dialog.getByRole('button', { name: 'Use this set' }).click();
    await expect(dialog.getByRole('button', { name: 'Assignee: Your Team set' })).toBeVisible();
    const saved = page.waitForResponse(
      (r) => r.url().endsWith('/api/cards') && r.request().method() === 'POST',
    );
    await dialog.getByRole('button', { name: /Create study/ }).click();
    const response = await saved;
    expect(response.status(), await response.text()).toBe(201);
    expect(response.request().postDataJSON().scope).toEqual({
      from: 'grounding',
      to: 'validation',
    });
    const study = await studyOf(page, question);
    expect([study.scope_from, study.scope_to]).toEqual(['grounding', 'validation']);
    expect(Object.keys(study.teams).sort()).toEqual([
      'experimentation',
      'grounding',
      'hypotheses',
      'validation',
    ]);
    expect(study.teams.hypotheses!.pack_id).toBe(hyp);
  });

  async function soloAgent(page: import('@playwright/test').Page) {
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const name = `Solo ${Date.now()}`;
    const made = await page.request.post('/api/agents', {
      headers,
      data: { name, stage: 'experimentation', harness: 'claude' },
    });
    expect(made.status()).toBe(201);
    return { name, id: ((await made.json()) as { id: string }).id };
  }

  test('one agent works a study alone, with no auditor', async ({ page }) => {
    const agent = await soloAgent(page);
    const question = `One agent, every stage ${Date.now()}`;
    const dialog = await composer(page);
    await dialog.getByRole('textbox', { name: 'Describe your study' }).fill(question);
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    const menu = dialog.getByRole('menu');
    await expect(menu.getByText('Agents', { exact: true })).toBeVisible();
    await menu.getByRole('menuitem', { name: new RegExp(agent.name) }).click();
    await expect(dialog.locator('.assignee-note')).toHaveCount(0);
    // An agent works only its own stage.
    await expectFixedStages(dialog, 'Stages: Experimentation');

    await dialog.getByRole('button', { name: /Create study/ }).click();
    await expect(dialog).toHaveCount(0);
    const study = await studyOf(page, question);
    expect([study.scope_from, study.scope_to]).toEqual(['experimentation', 'experimentation']);
    expect(study.assignee_type).toBe('agent');
    expect(study.assignee_id).toBe(agent.id);
    expect(study.teams).toEqual({});
  });

  test('the study buttons stay in one row', async ({ page }) => {
    const headers = { 'X-Workspace-ID': await labWorkspace(page.request) };
    const name = 'Sleep and memory consolidation in older adults';
    const made = await page.request.post('/api/researches', { headers, data: { name } });
    expect(made.status(), await made.text()).toBe(201);
    await playOpenCode(page, [
      {
        value: 'openrouter/nvidia/nemotron-3-ultra-550b-a55b',
        label: 'OpenRouter/Nemotron 3 Ultra 550B A55B',
      },
      { value: 'openrouter/z-ai/glm-5.3', label: 'OpenRouter/GLM-5.3' },
    ]);
    await page.setViewportSize({ width: 1280, height: 800 });
    const dialog = await composer(page);
    const row = dialog.locator('.property-line');
    const oneRow = async () => {
      const boxes = await row.locator('.property-pill').evaluateAll((pills) =>
        pills.map((pill) => {
          const { top, right } = pill.getBoundingClientRect();
          return { top: Math.round(top), right };
        }),
      );
      expect(new Set(boxes.map((b) => b.top)).size, JSON.stringify(boxes)).toBe(1);
      const line = (await row.boundingBox())!;
      expect(boxes.at(-1)!.right).toBeLessThanOrEqual(line.x + line.width + 0.5);
    };
    const pill = dialog.getByRole('button', { name: /^Work model:/ });
    // A menu is fitted a frame after it opens: inside the window, and inside the form from 848px up.
    const menuInside = (menu = dialog.getByRole('dialog', { name: 'Work model' })) =>
      expect(async () => {
        const box = (await menu.boundingBox())!;
        const view = page.viewportSize()!;
        const form = (await dialog.boundingBox())!;
        const wide = view.width >= 848;
        expect(box.x).toBeGreaterThanOrEqual(wide ? form.x : 8);
        expect(box.y).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(wide ? form.x + form.width : view.width - 8);
        expect(box.y + box.height).toBeLessThanOrEqual(view.height);
      }).toPass({ timeout: 5_000 });
    await oneRow();
    await pill.click();
    await expect(dialog.getByRole('combobox', { name: 'Search models' })).toBeFocused();
    await menuInside();
    await dialog.getByRole('option', { name: /^Nemotron 3 Ultra 550B A55B/ }).click();
    await expect(pill).toBeFocused();
    await expect(pill).toHaveAccessibleName('Work model: Nemotron 3 Ultra 550B A55B');
    await oneRow();
    // The shortest buttons, where the menu has least room on its left.
    await pill.click();
    await dialog.getByRole('option', { name: /^GLM-5.3/ }).click();
    await dialog.getByRole('button', { name: 'Study priority' }).click();
    await dialog.getByRole('menuitemradio', { name: 'Low' }).click();
    for (const width of [848, 960, 1280]) {
      await page.setViewportSize({ width, height: 800 });
      await pill.click();
      await menuInside();
      await page.keyboard.press('Escape');
    }
    await pill.click();
    await dialog.getByRole('option', { name: /^Nemotron 3 Ultra 550B A55B/ }).click();
    await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
    await dialog.getByRole('menuitem', { name: /^All built-in Teams/ }).click();
    await oneRow();
    await dialog.getByRole('button', { name: 'No project' }).click();
    await dialog.getByRole('menuitemradio', { name }).click();
    await expect(dialog.getByRole('button', { name, exact: true })).toBeVisible();
    await oneRow();
    for (const width of [848, 700, 390]) {
      await page.setViewportSize({ width, height: 800 });
      await pill.click();
      await menuInside();
      await page.keyboard.press('Escape');
      await expect(dialog).toBeVisible();
      // The row's other menus are fitted the same way.
      await dialog.getByRole('button', { name, exact: true }).click();
      await menuInside(dialog.getByRole('menu', { name: 'Choose project' }));
      await dialog.getByRole('button', { name: 'More study properties' }).click();
      await dialog.getByRole('menuitem', { name: /Set due date/ }).click();
      await menuInside(dialog.getByRole('dialog', { name: 'Choose due date' }));
      await page.keyboard.press('Escape');
      await dialog.getByRole('button', { name: /^Assignee:/ }).click();
      await menuInside(dialog.locator('.assignee-menu'));
      await page.keyboard.press('Escape');
    }
    // Tapping beside the narrow window's sheet closes the sheet, not the study being written.
    await pill.click();
    await page.mouse.click(195, 20);
    await expect(dialog.getByRole('dialog', { name: 'Work model' })).toHaveCount(0);
    await expect(dialog).toBeVisible();
  });

  test('the chosen work model shows when its menu reopens', async ({ page }) => {
    await playOpenCode(page, openWeightModels);
    for (const width of [1280, 848]) {
      await page.setViewportSize({ width, height: 800 });
      const dialog = await composer(page);
      const pill = dialog.getByRole('button', { name: /^Work model:/ });
      const menu = dialog.getByRole('dialog', { name: 'Work model' });
      for (const n of [6, 10, 20]) {
        await pill.click();
        await expect(menu.locator('.model-browser-foot')).toBeVisible();
        await menu.getByRole('option').nth(n).click();
        await pill.click();
        await chosenModelShows(menu);
        await page.keyboard.press('Escape');
      }
      await page.keyboard.press('Escape');
    }
    // A phone turned on its side: the sheet becomes a menu at its button.
    await page.setViewportSize({ width: 390, height: 844 });
    const dialog = await composer(page);
    const menu = dialog.getByRole('dialog', { name: 'Work model' });
    await dialog.getByRole('button', { name: /^Work model:/ }).click();
    await expect(menu.locator('.model-browser-foot')).toBeInViewport();
    await page.setViewportSize({ width: 844, height: 600 });
    await expect(menu.getByRole('combobox')).toBeInViewport({ ratio: 1 });
  });

  test('the chips sit on one row and stay reachable when narrow', async ({ page }, testInfo) => {
    const agent = await soloAgent(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    const noScroll = async () =>
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        ),
      ).toBeLessThanOrEqual(0);

    // With an agent picked, every chip fits one row in both palettes.
    let dialog = page.getByRole('dialog', { name: 'New study' });
    for (const [theme, palette] of [
      ['light', 'ash'],
      ['dark', 'midnight'],
    ] as const) {
      await page.goto('/#/studies');
      await page.evaluate(
        (p) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme: p })),
        palette,
      );
      await page.reload();
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
      dialog = await composer(page);
      await dialog.getByRole('button', { name: 'Assignees', exact: true }).click();
      await dialog.getByRole('menuitem', { name: new RegExp(agent.name) }).click();
      await dialog.getByRole('textbox', { name: 'Study title' }).fill('Sleep and memory');
      await expect(dialog.locator('.assignee-note')).toHaveCount(0);
      const row = dialog.getByRole('group', { name: 'Study properties' });
      for (const name of [
        `Assignee: ${agent.name}`,
        'Stages: Experimentation',
        'More study properties',
        'No project',
      ])
        await expect(row.getByRole('button', { name, exact: true })).toBeVisible();
      const tops = await row.evaluate((el) =>
        [...el.querySelectorAll('.property-pill')].map((c) =>
          Math.round(c.getBoundingClientRect().top),
        ),
      );
      expect(new Set(tops).size, String(tops)).toBe(1);
      await noScroll();
      const path = testInfo.outputPath(`new-study-${theme}.png`);
      await page.screenshot({ path });
      await testInfo.attach(`new-study-${theme}`, { path, contentType: 'image/png' });
    }

    // The date and project controls remain reachable on narrow screens.
    await page.setViewportSize({ width: 600, height: 800 });
    const row = dialog.getByRole('group', { name: 'Study properties' });
    await expect(row.getByRole('button', { name: 'No project' })).toBeVisible();
    await noScroll();
    await row.getByRole('button', { name: 'More study properties' }).click();
    await row.getByRole('menuitem', { name: /Set due date/ }).click();
    await expect(page.locator('.composer-calendar')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.composer-calendar')).toHaveCount(0);
  });
});
