import { test, expect } from './support';

test.describe('public dashboard', () => {
  test.beforeEach(async ({ admin }) => {
    const alice = await admin.post('/api/admin/people', {
      data: { name: 'Alice Public E2E', email: 'alice@public.test' },
    });
    const bob = await admin.post('/api/admin/people', {
      data: { name: 'Bob Public E2E', email: 'bob@public.test' },
    });
    const aliceBody = await alice.json();
    const bobBody = await bob.json();

    const team = await admin.post('/api/admin/teams', {
      data: { name: 'Team Public E2E', memberIds: [aliceBody.id, bobBody.id] },
    });
    const teamBody = await team.json();

    const episode = await admin.post('/api/admin/episodes', {
      data: { name: 'Pilot Public E2E', number: 1, playedOn: '2026-01-02' },
    });
    const episodeBody = await episode.json();

    const taskOne = await admin.post('/api/admin/tasks', {
      data: { episodeId: episodeBody.id, title: 'Prize task E2E' },
    });
    const taskOneBody = await taskOne.json();
    const taskTwo = await admin.post('/api/admin/tasks', {
      data: { episodeId: episodeBody.id, title: 'Live task E2E' },
    });
    const taskTwoBody = await taskTwo.json();

    expect(
      (await admin.put(`/api/admin/tasks/${taskOneBody.id}/scores`, {
        data: {
          entries: [
            { personId: aliceBody.id, points: 5 },
            { teamId: teamBody.id, points: 3 },
          ],
        },
      })).ok(),
    ).toBeTruthy();
    expect(
      (await admin.put(`/api/admin/tasks/${taskTwoBody.id}/scores`, {
        data: { entries: [{ personId: bobBody.id, points: 2 }] },
      })).ok(),
    ).toBeTruthy();
  });

  test('renders stats, standings, charts and the breakdown', async ({ page }) => {
    await page.goto('/');

    // Hero stats.
    const stats = page.locator('#hero-stats');
    await expect(stats).toBeVisible();
    await expect(stats.locator('.stat')).toHaveCount(4);
    await expect(stats).toContainText('Team Public E2E');

    // Team board with member point breakdown (Alice 5+3=8, Bob 2+3=5).
    const teamCard = page.locator('article.team-card').filter({ hasText: 'Team Public E2E' });
    await expect(teamCard).toBeVisible();
    await expect(teamCard.locator('.member-row')).toHaveCount(2);
    await expect(teamCard.locator('.member-row').filter({ hasText: 'Alice Public E2E' })).toContainText(
      '8',
    );
    await expect(teamCard.locator('.member-row').filter({ hasText: 'Bob Public E2E' })).toContainText(
      '5',
    );
    await expect(teamCard).toContainText('10');

    // Individual leaderboard, Alice first.
    const rows = page.locator('.rank-list--rich .rank-row');
    await expect(rows).toHaveCount(2);
    await expect(rows.first()).toContainText('Alice Public E2E');
    await expect(rows.first().locator('.rank-points')).toContainText('8');

    // Chart: cumulative by contestant draws one line per person.
    await page.locator('[data-chart-entity="people"]').click();
    await expect(page.locator('#chart-wrap svg')).toBeVisible();
    await expect(page.locator('#chart-legend .legend-item')).toHaveCount(2);
    await expect(page.locator('#chart-wrap .series-line')).toHaveCount(2);
    await expect(page.locator('#chart-table table tbody tr')).toHaveCount(1);

    // Switch to the per-episode point distribution view.
    await page.locator('[data-chart-mode="distribution"]').click();
    await expect(page.locator('#chart-wrap .series-bar')).toHaveCount(2);
    await expect(page.locator('[data-chart-mode="distribution"]')).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await expect(page.locator('#distribution-summary')).not.toBeEmpty();

    // Breakdown: episode scorecard with one column per task.
    await expect(page.locator('#episode-body table.score-table')).toBeVisible();
    await expect(page.locator('#episode-body table.score-table thead th.task-col')).toHaveCount(2);
    await expect(page.locator('#episode-body table.score-table tbody tr').first()).toBeVisible();
    expect(await page.locator('#episode-body table.score-table tbody tr').count()).toBeGreaterThanOrEqual(3);
    await expect(page.locator('#episode-body .task-key li')).toHaveCount(2);
    await expect(page.locator('#episode-body .task-key')).toContainText('Prize task E2E');

    // Switch to the all-episodes history view.
    await page.locator('[data-breakdown-view="history"]').click();
    await expect(page.locator('.history-table')).toBeVisible();
    await expect(page.locator('.history-table tbody tr').first()).toBeVisible();
    await expect(page.locator('.history-episodes .history-ep')).toHaveCount(1);

    // Standings view switch: individuals only hides the team cards.
    await page.locator('[data-standings-view="individuals"]').click();
    await expect(page.locator('article.team-card')).toHaveCount(0);
    await expect(page.locator('.rank-list--rich .rank-row')).toHaveCount(2);
    await page.locator('[data-standings-view="teams"]').click();
    await expect(page.locator('article.team-card')).toHaveCount(1);
  });
});
