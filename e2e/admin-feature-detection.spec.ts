import { test, expect, createPerson, createEpisode, createTask, loginUI, confirmDialog, getState } from './support';
import type { Route } from '@playwright/test';

/** Fails a feature endpoint the way an older server would. */
function unavailable(route: Route, status = 404) {
  return route.request().method() === 'HEAD'
    ? route.fulfill({ status })
    : route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify({ error: status === 501 ? 'not implemented' : 'not found' }),
      });
}

test.describe('admin feature detection', () => {
  test('hides phase-one tools when their endpoints are missing, without console errors', async ({
    page,
    admin,
  }) => {
    const alice = await createPerson(admin, 'Detect Alice E2E');
    const episode = await createEpisode(admin, 'Detect Episode E2E', 1);
    const task = await createTask(admin, episode.id, 'Detect Task E2E');

    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    page.on('console', (message) => {
      if (message.type() !== 'error') return;
      // A 404/501 endpoint legitimately logs a resource error in Chromium.
      if (/Failed to load resource/i.test(message.text())) return;
      consoleErrors.push(message.text());
    });
    page.on('pageerror', (error) => pageErrors.push(error.message));

    let backupCalls = 0;
    let rankingCalls = 0;
    let exportCalls = 0;
    await page.route('**/api/admin/backups**', async (route) => {
      backupCalls += 1;
      await unavailable(route);
    });
    await page.route('**/api/admin/ranking**', async (route) => {
      rankingCalls += 1;
      await unavailable(route);
    });
    await page.route('**/api/admin/export**', async (route) => {
      exportCalls += 1;
      await unavailable(route);
    });
    await page.route('**/api/admin/undo**', (route) => unavailable(route, 501));
    await page.route('**/api/admin/import**', (route) => unavailable(route, 501));

    await loginUI(page);
    await expect(page.locator('#console-view')).toBeVisible();

    // Every detection probe ran and the panels stay out of the way.
    await expect.poll(() => backupCalls).toBeGreaterThan(0);
    await expect.poll(() => rankingCalls).toBeGreaterThan(0);
    await expect.poll(() => exportCalls).toBeGreaterThan(0);
    await expect(page.locator('#backups-panel')).toBeHidden();
    await expect(page.locator('#ranking-panel')).toBeHidden();
    await expect(page.locator('#data-panel')).toBeHidden();

    // The undo affordance degrades to a calm info toast, not an error.
    await page.locator('#upload-episode').selectOption(String(episode.id));
    await page.locator('#score-task').selectOption(String(task.id));
    await page.locator('#score-subject').selectOption(String(alice.id));
    await page.locator('#score-points').fill('3');
    await page.locator('#add-row-btn').click();
    await page.locator('#save-scores').click();
    await confirmDialog(page);

    const undoAction = page.locator('.toast--with-action .toast__action');
    await expect(undoAction).toHaveText('Undo');
    await undoAction.click();

    await expect(
      page.locator('.toast--info').filter({ hasText: 'Undo is not available on this server.' }),
    ).toBeVisible();
    await expect(page.locator('#undo-btn')).toBeHidden();
    await expect(page.locator('.toast--error')).toHaveCount(0);

    // The score was still saved; only the unavailable affordance was hidden.
    expect((await getState(admin)).scores.length).toBeGreaterThan(0);

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
  });
});
