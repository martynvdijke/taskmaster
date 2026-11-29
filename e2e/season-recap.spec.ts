import {
  test,
  expect,
  createPerson,
  createTeam,
  createEpisode,
  createTask,
  replaceTaskScores,
} from './support';

test.describe('season recap', () => {
  test('?recap=season renders champions, final standings and every episode', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Season Alice E2E');
    const bob = await createPerson(admin, 'Season Bob E2E');
    const carol = await createPerson(admin, 'Season Carol E2E');
    const teamA = await createTeam(admin, 'Season Team A E2E', [alice.id, bob.id]);
    const teamB = await createTeam(admin, 'Season Team B E2E', [carol.id]);

    const one = await createEpisode(admin, 'Season Episode One E2E', 1, '2026-01-10');
    const two = await createEpisode(admin, 'Season Episode Two E2E', 2, '2026-02-10');
    const firstTask = await createTask(admin, one.id, 'Season First Task E2E');
    const secondTask = await createTask(admin, one.id, 'Season Second Task E2E');
    const thirdTask = await createTask(admin, two.id, 'Season Third Task E2E');

    await replaceTaskScores(admin, firstTask.id, [
      { personId: alice.id, points: 8 },
      { personId: bob.id, points: 3 },
    ]);
    await replaceTaskScores(admin, secondTask.id, [
      { personId: alice.id, points: 2 },
      { personId: bob.id, points: 5 },
    ]);
    await replaceTaskScores(admin, thirdTask.id, [
      { personId: bob.id, points: 7 },
      { personId: carol.id, points: 4 },
    ]);

    await page.goto('/?recap=season');

    await expect(page.locator('.recap')).toBeVisible();
    await expect(page.locator('body')).toHaveClass(/page--recap/);
    await expect(page).toHaveTitle('Season recap — Taskmaster Points');

    // Header and season totals.
    await expect(page.locator('.recap__head h1')).toHaveText('The season in review');
    await expect(page.locator('.recap__meta')).toContainText('2 episodes');
    await expect(page.locator('.recap__meta')).toContainText('3 tasks');
    await expect(page.locator('.recap__meta')).toContainText('6 scores');

    // Champions: Bob 15, Team A 25, Alice's 8-point task.
    const champs = page.locator('.recap-season__champ');
    await expect(champs).toHaveCount(3);
    await expect(champs.nth(0)).toContainText('Season Bob E2E');
    await expect(champs.nth(1)).toContainText(teamA.name);
    await expect(champs.nth(2)).toContainText('Season Alice E2E');
    await expect(champs.nth(2)).toContainText('8 points');
    await expect(champs.nth(2)).toContainText('E1');

    // Final standings: teams first, contestants second.
    const teamTable = page.locator('.recap-season__tables table').nth(0);
    await expect(teamTable.locator('tbody tr')).toHaveCount(2);
    await expect(teamTable.locator('tbody tr').first()).toContainText(teamA.name);
    await expect(teamTable.locator('tbody tr').first()).toContainText('25');
    await expect(teamTable.locator('tbody tr').nth(1)).toContainText(teamB.name);
    await expect(teamTable.locator('tbody tr').nth(1)).toContainText('4');

    const peopleTable = page.locator('.recap-season__tables table').nth(1);
    await expect(peopleTable.locator('tbody tr')).toHaveCount(3);
    await expect(peopleTable.locator('tbody tr').first()).toContainText('Season Bob E2E');
    await expect(peopleTable.locator('tbody tr').first()).toContainText('15');
    await expect(peopleTable).toContainText('Season Alice E2E');
    await expect(peopleTable).toContainText('Season Carol E2E');

    // Episode by episode, oldest first.
    const episodeRows = page.locator('.recap-season__episodes-table tbody tr');
    await expect(episodeRows).toHaveCount(2);
    await expect(episodeRows.nth(0)).toContainText('E1');
    await expect(episodeRows.nth(0)).toContainText('Season Alice E2E');
    await expect(episodeRows.nth(0)).toContainText(teamA.name);
    await expect(episodeRows.nth(1)).toContainText('E2');
    await expect(episodeRows.nth(1)).toContainText('Season Bob E2E');
    await expect(episodeRows.nth(0).locator('a')).toHaveAttribute('href', `/?recap=${one.id}`);

    // Every scored episode keeps its task-by-task matrix.
    await expect(page.locator('.recap-season__episode')).toHaveCount(2);
    await expect(page.locator('.recap-season__episode .score-table')).toHaveCount(2);
  });

  test('board and episode recap link to the season recap', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Season Link Alice E2E');
    const episode = await createEpisode(admin, 'Season Link Episode E2E', 1, '2026-03-01');
    const task = await createTask(admin, episode.id, 'Season Link Task E2E');
    await replaceTaskScores(admin, task.id, [{ personId: alice.id, points: 5 }]);

    await page.goto('/');
    const boardLink = page.locator('a[href="/?recap=season"]');
    await expect(boardLink).toBeVisible();
    await boardLink.click();
    await expect(page).toHaveURL(/\/?\?recap=season$/);
    await expect(page.locator('.recap__head h1')).toHaveText('The season in review');

    await page.goto(`/?recap=${episode.id}`);
    await expect(page.locator('a[href="/?recap=season"]')).toContainText('Full season recap');
  });
});
