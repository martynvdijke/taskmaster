import {
  test,
  expect,
  createPerson,
  createEpisode,
  replaceEpisodeScores,
  loginUI,
  getState,
} from './support';

test.describe('admin ranking tie-break', () => {
  test('reflects wins, persists name, and reorders tied players', async ({ page, admin }) => {
    // Equal totals (10 each), but Bob has more episode wins (2 vs 1).
    const alice = await createPerson(admin, 'Tiebreak Alice E2E');
    const bob = await createPerson(admin, 'Tiebreak Bob E2E');
    const one = await createEpisode(admin, 'Tiebreak One E2E', 1, '2026-08-01');
    const two = await createEpisode(admin, 'Tiebreak Two E2E', 2, '2026-08-08');
    const three = await createEpisode(admin, 'Tiebreak Three E2E', 3, '2026-08-15');

    await replaceEpisodeScores(admin, one.id, [{ personId: alice.id, points: 10 }]);
    await replaceEpisodeScores(admin, two.id, [{ personId: bob.id, points: 3 }]);
    await replaceEpisodeScores(admin, three.id, [{ personId: bob.id, points: 7 }]);

    const state = await getState(admin);
    expect(state.leaderboard.individuals.map((entry) => entry.name).slice(0, 2)).toEqual([
      'Tiebreak Bob E2E',
      'Tiebreak Alice E2E',
    ]);

    await loginUI(page);
    const panel = page.locator('#ranking-panel');
    await expect(panel).toBeVisible();
    const select = page.locator('#tiebreak-select');
    await expect(select).toHaveValue('wins');

    await select.selectOption('name');
    await expect(page.locator('.toast--success').filter({ hasText: 'Tie-break updated.' })).toBeVisible();
    await expect(select).toHaveValue('name');

    // The server persisted the setting and reordered the leaderboard.
    await expect
      .poll(async () => (await getState(admin)).leaderboard.individuals[0]?.name)
      .toBe('Tiebreak Alice E2E');

    // A reload still shows the saved setting.
    await page.reload();
    await expect(page.locator('#console-view')).toBeVisible();
    await expect(page.locator('#ranking-panel')).toBeVisible();
    await expect(page.locator('#tiebreak-select')).toHaveValue('name');

    // The public individual leaderboard follows the new ordering.
    await page.goto('/');
    const firstRow = page.locator('.rank-list--rich .rank-row').first();
    await expect(firstRow).toContainText('Tiebreak Alice E2E');
  });
});
