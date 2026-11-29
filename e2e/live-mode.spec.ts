import {
  test,
  expect,
  createPerson,
  createTeam,
  createEpisode,
  createTask,
  replaceEpisodeScores,
  replaceTaskScores,
} from './support';

test.describe('live mode', () => {
  test('renders a chrome-free board and refreshes from /api/state', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Live Alice E2E');
    const bob = await createPerson(admin, 'Live Bob E2E');
    const carol = await createPerson(admin, 'Live Carol E2E');
    const team = await createTeam(admin, 'Live Team E2E', [alice.id, bob.id]);
    const otherTeam = await createTeam(admin, 'Live Team Two E2E', [carol.id]);
    const episode = await createEpisode(admin, 'Live Episode E2E', 1, '2026-04-01');
    const task = await createTask(admin, episode.id, 'Live Task E2E');
    await replaceEpisodeScores(admin, episode.id, [
      { personId: alice.id, points: 5 },
      { personId: bob.id, points: 2 },
      { teamId: team.id, points: 3 },
    ]);
    await replaceTaskScores(admin, task.id, [
      { personId: alice.id, points: 4 },
      { personId: bob.id, points: -1 },
      { personId: carol.id, points: 2 },
    ]);

    let stateRequests = 0;
    page.on('request', (request) => {
      if (new URL(request.url()).pathname === '/api/state') stateRequests += 1;
    });

    await page.goto('/?view=live');

    // Chrome-free: site navigation and admin affordances are gone.
    await expect(page.locator('#live-shell')).toBeVisible();
    await expect(page.locator('body')).toHaveClass(/page--live/);
    await expect(page.locator('.site-head')).toBeHidden();
    await expect(page.locator('.site-nav')).toBeHidden();
    await expect(page.locator('#save-scores')).toHaveCount(0);
    await expect(page.locator('a[href="/admin"]:visible')).toHaveCount(0);

    // Team standings on the left.
    const teamRow = page.locator('#live-teams .live-row').filter({ hasText: 'Live Team E2E' });
    await expect(teamRow).toHaveCount(1);
    // Direct 3 + Alice (5 + 4) + Bob (2 - 1).
    await expect(teamRow.locator('.live-points')).toHaveText('13');

    const otherRow = page.locator('#live-teams .live-row').filter({ hasText: otherTeam.name });
    await expect(otherRow.locator('.live-points')).toHaveText('2');

    // Task x team matrix on the right.
    const matrix = page.locator('#live-scores .live-matrix');
    await expect(matrix).toBeVisible();
    const headers = matrix.locator('thead th');
    await expect(headers).toHaveCount(3);
    await expect(headers.nth(0)).toHaveText('Task');
    await expect(headers.nth(1)).toHaveText(team.name);
    await expect(headers.nth(2)).toHaveText(otherTeam.name);

    const taskRow = matrix.locator('tbody tr').filter({ hasText: 'Live Task E2E' });
    await expect(taskRow).toHaveCount(1);
    await expect(taskRow.locator('th')).toContainText('E1');
    const cells = taskRow.locator('td');
    await expect(cells).toHaveCount(2);
    // Alice 4 + Bob -1; Carol 2.
    await expect(cells.nth(0)).toHaveText('3');
    await expect(cells.nth(1)).toHaveText('2');

    await expect(page.locator('#live-clock')).toHaveText(/^Updated \d{2}:\d{2}:\d{2}$/);

    // A score change seeded through the admin API is picked up by the 10s poll.
    await replaceEpisodeScores(admin, episode.id, [
      { personId: alice.id, points: 9 },
      { personId: bob.id, points: 2 },
      { teamId: team.id, points: 3 },
    ]);
    await expect(teamRow.locator('.live-points')).toHaveText('17', { timeout: 15_000 });

    // The refresh really is a repeat request to /api/state.
    await expect.poll(() => stateRequests, { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
  });
});
