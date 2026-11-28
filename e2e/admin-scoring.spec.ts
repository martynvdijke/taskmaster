import {
  test,
  expect,
  ADMIN_PASSWORD,
  UMAMI_DEFAULTS,
  createPerson,
  createTeam,
  createEpisode,
  createTask,
  replaceTaskScores,
  replaceEpisodeScores,
  loginUI,
  getState,
} from './support';

test.describe('task-level scoring', () => {
  test('saving one task through the task endpoint preserves the other task', async ({ admin }) => {
    const alice = await createPerson(admin, 'Score Alice E2E');
    const bob = await createPerson(admin, 'Score Bob E2E');
    const team = await createTeam(admin, 'Score Team E2E', [alice.id, bob.id]);
    const episode = await createEpisode(admin, 'Score Episode E2E', 1, '2026-02-03');
    const taskOne = await createTask(admin, episode.id, 'Task One E2E');
    const taskTwo = await createTask(admin, episode.id, 'Task Two E2E');

    // Task one: a person and the team. Task two: the other person.
    await replaceTaskScores(admin, taskOne.id, [
      { personId: alice.id, points: 5 },
      { teamId: team.id, points: 3 },
    ]);
    await replaceTaskScores(admin, taskTwo.id, [{ personId: bob.id, points: 2 }]);

    let state = await getState(admin);
    const taskOneScores = state.scores.filter((s) => s.taskId === taskOne.id);
    const taskTwoScores = state.scores.filter((s) => s.taskId === taskTwo.id);
    expect(taskOneScores).toHaveLength(2);
    expect(taskTwoScores).toHaveLength(1);

    // Standings combine both tasks and award team points to members.
    const aliceBoard = state.leaderboard.individuals.find((p) => p.personId === alice.id);
    const bobBoard = state.leaderboard.individuals.find((p) => p.personId === bob.id);
    expect(aliceBoard?.points).toBe(8); // 5 + team 3
    expect(bobBoard?.points).toBe(5); // 2 + team 3
    const teamBoard = state.leaderboard.teams.find((t) => t.teamId === team.id);
    expect(teamBoard?.points).toBe(3);
    expect(teamBoard?.memberPoints).toBe(7);
    expect(teamBoard?.totalPoints).toBe(10);

    // Cumulative series and per-episode distribution reflect both tasks.
    expect(state.series.at(-1)?.points[String(alice.id)]).toBe(8);
    expect(state.series.at(-1)?.points[String(bob.id)]).toBe(5);
    expect(state.episodeDistribution.at(-1)?.points[String(alice.id)]).toBe(8);
    expect(state.episodeDistribution.at(-1)?.points[String(bob.id)]).toBe(5);

    // Per-task point distribution exists for both tasks in the episode.
    const taskDistribution = state.taskEpisodeDistribution.at(-1)?.points;
    expect(taskDistribution?.[String(taskOne.id)]).toBe(8); // 5 person + 3 team
    expect(taskDistribution?.[String(taskTwo.id)]).toBe(2);

    // Re-save only task two. Task one must survive — the original regression.
    await replaceTaskScores(admin, taskTwo.id, [
      { personId: alice.id, points: 4 },
      { personId: bob.id, points: 1 },
    ]);

    state = await getState(admin);
    expect(state.scores.filter((s) => s.taskId === taskOne.id)).toHaveLength(2);
    expect(
      state.scores
        .filter((s) => s.taskId === taskOne.id)
        .map((s) => s.points)
        .sort(),
    ).toEqual([3, 5]);
    const refreshedTaskTwo = state.scores.filter((s) => s.taskId === taskTwo.id);
    expect(refreshedTaskTwo).toHaveLength(2);
    expect(refreshedTaskTwo.reduce((sum, s) => sum + s.points, 0)).toBe(5);

    // The task two replacement only touched task two: Alice's board points
    // change from 8 to 12 (5 + team 3 + new 4).
    expect(state.leaderboard.individuals.find((p) => p.personId === alice.id)?.points).toBe(12);
  });

  test('the legacy episode-scores endpoint preserves unrelated task scopes', async ({ admin }) => {
    const alice = await createPerson(admin, 'Legacy Alice E2E');
    const bob = await createPerson(admin, 'Legacy Bob E2E');
    const episode = await createEpisode(admin, 'Legacy Episode E2E', 1);
    const taskOne = await createTask(admin, episode.id, 'Legacy Task One E2E');
    const taskTwo = await createTask(admin, episode.id, 'Legacy Task Two E2E');

    await replaceTaskScores(admin, taskOne.id, [{ personId: alice.id, points: 6 }]);
    await replaceTaskScores(admin, taskTwo.id, [{ personId: bob.id, points: 2 }]);

    // Legacy endpoint: payload only mentions task two.
    await replaceEpisodeScores(admin, episode.id, [
      { taskId: taskTwo.id, personId: bob.id, points: 9 },
    ]);

    const state = await getState(admin);
    const taskOneScores = state.scores.filter((s) => s.taskId === taskOne.id);
    const taskTwoScores = state.scores.filter((s) => s.taskId === taskTwo.id);

    expect(taskOneScores).toHaveLength(1);
    expect(taskOneScores[0].personId).toBe(alice.id);
    expect(taskOneScores[0].points).toBe(6);

    expect(taskTwoScores).toHaveLength(1);
    expect(taskTwoScores[0].personId).toBe(bob.id);
    expect(taskTwoScores[0].points).toBe(9);

    // Episode-level (no task) scores are a separate scope and also survive.
    await replaceEpisodeScores(admin, episode.id, [
      { personId: alice.id, points: 1 },
      { taskId: taskTwo.id, personId: bob.id, points: 9 },
    ]);
    const after = await getState(admin);
    expect(after.scores.filter((s) => s.taskId === taskOne.id)).toHaveLength(1);
    expect(after.scores.filter((s) => s.taskId === null)).toHaveLength(1);
  });

  test('scoring two tasks one at a time in the console keeps both', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'UI Alice E2E');
    const bob = await createPerson(admin, 'UI Bob E2E');
    const episode = await createEpisode(admin, 'UI Episode E2E', 1);
    const taskOne = await createTask(admin, episode.id, 'UI Task One E2E');
    const taskTwo = await createTask(admin, episode.id, 'UI Task Two E2E');

    await loginUI(page);

    // Select the episode (the only one) and stage task one for Alice.
    await page.locator('#upload-episode').selectOption(String(episode.id));
    await page.locator('#score-task').selectOption(String(taskOne.id));
    await page.locator('#score-subject').selectOption(String(alice.id));
    await page.locator('#score-points').fill('7');
    await page.locator('#add-row-btn').click();
    await expect(page.locator('#draft-count')).toContainText('1 row staged');
    await page.locator('#save-scores').click();
    await page.locator('#confirm-dialog').locator('#confirm-ok').click();

    await expect
      .poll(async () => (await getState(admin)).scores.length, { timeout: 10_000 })
      .toBe(1);

    // Stage task two for Bob and save. This must not wipe task one.
    await page.locator('#score-task').selectOption(String(taskTwo.id));
    await page.locator('#score-subject').selectOption(String(bob.id));
    await page.locator('#score-points').fill('4');
    await page.locator('#add-row-btn').click();
    await expect(page.locator('#draft-count')).toContainText('1 row staged');
    await page.locator('#save-scores').click();
    await page.locator('#confirm-dialog').locator('#confirm-ok').click();

    await expect
      .poll(async () => {
        const state = await getState(admin);
        return state.scores
          .map((s) => `${s.taskId}:${s.personId}:${s.points}`)
          .sort()
          .join('|');
      })
      .toBe(
        [
          `${taskOne.id}:${alice.id}:7`,
          `${taskTwo.id}:${bob.id}:4`,
        ]
          .sort()
          .join('|'),
      );

    // The public page shows both task columns and both scores.
    await page.goto('/');
    await expect(page.locator('#episode-meta')).toContainText('2 tasks · 2 scores');
    await expect(page.locator('#episode-body table.score-table thead th.task-col')).toHaveCount(2);

    const aliceRow = page
      .locator('#episode-body table.score-table tbody tr')
      .filter({ hasText: 'UI Alice E2E' });
    const bobRow = page
      .locator('#episode-body table.score-table tbody tr')
      .filter({ hasText: 'UI Bob E2E' });
    await expect(aliceRow).toBeVisible();
    await expect(bobRow).toBeVisible();
    await expect(aliceRow).toContainText('7');
    await expect(bobRow).toContainText('4');

    const taskKey = page.locator('#episode-body .task-key');
    await expect(taskKey).toContainText('UI Task One E2E');
    await expect(taskKey).toContainText('UI Task Two E2E');
  });
});
