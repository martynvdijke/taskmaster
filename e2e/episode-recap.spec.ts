import {
  test,
  expect,
  createPerson,
  createEpisode,
  createTask,
  replaceTaskScores,
} from './support';

test.describe('episode recap', () => {
  test('?recap renders a read-only episode recap with the task matrix and a standout', async ({
    page,
    admin,
  }) => {
    const alice = await createPerson(admin, 'Recap Alice E2E');
    const bob = await createPerson(admin, 'Recap Bob E2E');
    const episode = await createEpisode(admin, 'Recap Episode E2E', 1, '2026-05-14');
    const prize = await createTask(admin, episode.id, 'Recap Prize E2E');
    const live = await createTask(admin, episode.id, 'Recap Live E2E');

    await replaceTaskScores(admin, prize.id, [
      { personId: alice.id, points: 8 },
      { personId: bob.id, points: 3 },
    ]);
    await replaceTaskScores(admin, live.id, [
      { personId: alice.id, points: 2 },
      { personId: bob.id, points: 5 },
    ]);

    await page.goto(`/?recap=${episode.id}`);

    await expect(page.locator('.recap')).toBeVisible();
    await expect(page.locator('body')).toHaveClass(/page--recap/);

    // Read-only chrome: no site nav, no admin forms.
    await expect(page.locator('.site-head')).toBeHidden();
    await expect(page.locator('.site-nav')).toBeHidden();
    await expect(page.locator('#save-scores')).toHaveCount(0);
    await expect(page.locator('input[type="file"]')).toHaveCount(0);

    // Episode identity and metadata.
    const heading = page.locator('.recap__head h1');
    await expect(heading).toContainText('Episode 1');
    await expect(heading).toContainText('Recap Episode E2E');
    await expect(page.locator('.recap__meta')).toContainText('14 May 2026');
    await expect(page.locator('.recap__meta')).toContainText('2 tasks');
    await expect(page.locator('.recap__meta')).toContainText('4 scores');

    // Task-by-task matrix: one column per task plus a row per contestant.
    const matrix = page.locator('.recap-scorecard table.score-table');
    await expect(matrix).toBeVisible();
    await expect(matrix.locator('thead th.task-col')).toHaveCount(2);
    await expect(matrix.locator('tbody tr').filter({ hasText: 'Recap Alice E2E' })).toHaveCount(1);
    await expect(matrix.locator('tbody tr').filter({ hasText: 'Recap Bob E2E' })).toHaveCount(1);

    // Standout performer (Alice 10 vs Bob 8) and the highest single score.
    const winners = page.locator('.recap-winners');
    await expect(winners).toBeVisible();
    await expect(winners.locator('.recap-winner__name').first()).toHaveText('Recap Alice E2E');
    await expect(winners.locator('.recap-winner__pts').first()).toContainText('10');
    await expect(page.locator('.recap-note')).toContainText('Highest single score');
    await expect(page.locator('.recap-note')).toContainText('Recap Alice E2E');
    await expect(page.locator('.recap-note')).toContainText('8');

    // Standings-after table is present.
    await expect(page.locator('.recap-table tbody tr')).toHaveCount(2);
  });
});
