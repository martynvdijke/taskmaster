import {
  test,
  expect,
  createPerson,
  createEpisode,
  replaceEpisodeScores,
  getState,
} from './support';

test.describe('streak and derived leaderboard fields', () => {
  test('state and the board surface firsts, currentStreak and episodesScored', async ({
    page,
    admin,
  }) => {
    const alice = await createPerson(admin, 'Streak Alice E2E');
    const bob = await createPerson(admin, 'Streak Bob E2E');
    const one = await createEpisode(admin, 'Streak One E2E', 1, '2026-06-01');
    const two = await createEpisode(admin, 'Streak Two E2E', 2, '2026-06-08');
    const three = await createEpisode(admin, 'Streak Three E2E', 3, '2026-06-15');

    // Alice wins all three; Bob scores in two with a gap in the middle.
    await replaceEpisodeScores(admin, one.id, [
      { personId: alice.id, points: 5 },
      { personId: bob.id, points: 1 },
    ]);
    await replaceEpisodeScores(admin, two.id, [{ personId: alice.id, points: 4 }]);
    await replaceEpisodeScores(admin, three.id, [
      { personId: alice.id, points: 3 },
      { personId: bob.id, points: 2 },
    ]);

    const state = await getState(admin);
    const aliceRow = state.leaderboard.individuals.find((entry) => entry.personId === alice.id);
    const bobRow = state.leaderboard.individuals.find((entry) => entry.personId === bob.id);

    expect(aliceRow?.firsts).toBe(3);
    expect(aliceRow?.episodesScored).toBe(3);
    expect(aliceRow?.currentStreak).toBe(3);
    expect(bobRow?.firsts).toBe(0);
    expect(bobRow?.episodesScored).toBe(2);
    expect(bobRow?.currentStreak).toBe(1);

    await page.goto('/');
    const board = page.locator('.rank-list--rich');
    await expect(board).toBeVisible();

    const aliceCard = board.locator('.rank-row').filter({ hasText: 'Streak Alice E2E' });
    const aliceRecord = aliceCard.locator('.record');
    await expect(aliceRecord).toContainText('3 episodes');
    await expect(aliceRecord).toContainText('3 wins');
    await expect(aliceRecord).toContainText('3 in a row');

    const bobCard = board.locator('.rank-row').filter({ hasText: 'Streak Bob E2E' });
    const bobRecord = bobCard.locator('.record');
    await expect(bobRecord).toContainText('2 episodes');
    await expect(bobRecord).not.toContainText('wins');
    // A streak of one is deliberately not advertised on the board.
    await expect(bobRecord).not.toContainText('in a row');

    // The same server-derived fields feed the profile dialog.
    await aliceCard.locator('.row-open').click();
    await expect(page.locator('#profile-dialog')).toBeVisible();
    const stat = (label: string) =>
      page.locator('.profile__stats > div').filter({ hasText: label }).locator('dd');
    await expect(stat('Episodes scored')).toHaveText('3');
    await expect(stat('Episode wins')).toHaveText('3');
    await expect(stat('Current streak')).toHaveText('3');
  });
});
