import {
  test,
  expect,
  createPerson,
  createTeam,
  createEpisode,
  replaceEpisodeScores,
} from './support';

test.describe('live mode', () => {
  test('renders a chrome-free board and refreshes from /api/state', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Live Alice E2E');
    const bob = await createPerson(admin, 'Live Bob E2E');
    const team = await createTeam(admin, 'Live Team E2E', [alice.id, bob.id]);
    const episode = await createEpisode(admin, 'Live Episode E2E', 1, '2026-04-01');
    await replaceEpisodeScores(admin, episode.id, [
      { personId: alice.id, points: 5 },
      { personId: bob.id, points: 2 },
      { teamId: team.id, points: 3 },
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

    // Team + individual standings.
    const teamRow = page.locator('#live-teams .live-row').filter({ hasText: 'Live Team E2E' });
    await expect(teamRow).toHaveCount(1);
    // Direct 3 + Alice 5 + Bob 2.
    await expect(teamRow.locator('.live-points')).toHaveText('10');

    const aliceRow = page.locator('#live-people .live-row').filter({ hasText: 'Live Alice E2E' });
    const bobRow = page.locator('#live-people .live-row').filter({ hasText: 'Live Bob E2E' });
    await expect(aliceRow).toHaveCount(1);
    await expect(bobRow).toHaveCount(1);
    // Alice 5 + team 3, Bob 2 + team 3.
    await expect(aliceRow.locator('.live-points')).toHaveText('8');
    await expect(bobRow.locator('.live-points')).toHaveText('5');

    await expect(page.locator('#live-clock')).toHaveText(/^Updated \d{2}:\d{2}:\d{2}$/);

    // A score change seeded through the admin API is picked up by the 10s poll.
    await replaceEpisodeScores(admin, episode.id, [
      { personId: alice.id, points: 9 },
      { personId: bob.id, points: 2 },
      { teamId: team.id, points: 3 },
    ]);
    await expect(aliceRow.locator('.live-points')).toHaveText('12', { timeout: 15_000 });

    // The refresh really is a repeat request to /api/state.
    await expect.poll(() => stateRequests, { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
  });
});
