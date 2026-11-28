import { readFile } from 'node:fs/promises';
import {
  test,
  expect,
  createPerson,
  createTeam,
  createEpisode,
  createTask,
  replaceTaskScores,
  loginUI,
  confirmDialog,
  getState,
} from './support';

const EXPORT_KEYS = [
  'app',
  'episodes',
  'exportedAt',
  'people',
  'scores',
  'settings',
  'tasks',
  'teams',
  'version',
];

test.describe('admin export / import', () => {
  test('exports the documented JSON shape and round-trips through import', async ({
    page,
    admin,
  }) => {
    const alice = await createPerson(admin, 'Export Alice E2E');
    const bob = await createPerson(admin, 'Export Bob E2E');
    const team = await createTeam(admin, 'Export Team E2E', [alice.id, bob.id]);
    const episode = await createEpisode(admin, 'Export Episode E2E', 1, '2026-07-04');
    const taskOne = await createTask(admin, episode.id, 'Export Task One E2E');
    const taskTwo = await createTask(admin, episode.id, 'Export Task Two E2E');

    await replaceTaskScores(admin, taskOne.id, [
      { personId: alice.id, points: 6 },
      { teamId: team.id, points: 2 },
    ]);
    await replaceTaskScores(admin, taskTwo.id, [{ personId: bob.id, points: 4 }]);

    const before = await getState(admin);

    await loginUI(page);
    await expect(page.locator('#data-panel')).toBeVisible();

    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.locator('#export-json').click(),
    ]);
    const path = await download.path();
    expect(path).toBeTruthy();
    const raw = await readFile(path!, 'utf8');
    const exported = JSON.parse(raw) as Record<string, unknown>;

    // Top-level keys are exactly the documented set.
    expect(Object.keys(exported).sort()).toEqual(EXPORT_KEYS);
    expect(exported.app).toBe('taskmaster');
    expect(typeof exported.version).toBe('string');
    expect(Array.isArray(exported.people)).toBe(true);
    expect(Object.keys(exported.settings as Record<string, unknown>).sort()).toEqual([
      'adminPasswordOverridden',
      'ranking',
      'umami',
    ]);

    // Import requires the confirm step: summary appears, submit stays disabled
    // until the checkbox is ticked.
    const confirmWrap = page.locator('#import-confirm-wrap');
    const submit = page.locator('#import-submit');
    await page.locator('#import-file').setInputFiles({
      name: 'taskmaster-export.json',
      mimeType: 'application/json',
      buffer: Buffer.from(raw, 'utf8'),
    });

    await expect(page.locator('#import-summary')).toBeVisible();
    await expect(confirmWrap).toBeVisible();
    await expect(submit).toBeDisabled();

    await page.locator('#import-confirm').check();
    await expect(submit).toBeEnabled();

    const importRequestPromise = page.waitForRequest(
      (request) =>
        request.method() === 'POST' && new URL(request.url()).pathname === '/api/admin/import',
    );
    await submit.click();
    await confirmDialog(page);

    const importRequest = await importRequestPromise;
    const importPayload = importRequest.postDataJSON() as {
      confirm?: boolean;
      mode?: string;
      data?: unknown;
    };
    expect(importPayload.confirm).toBe(true);
    expect(importPayload.mode).toBe('replace');
    expect(importPayload.data).toBeTruthy();

    await expect(page.locator('.toast--success').filter({ hasText: 'Board replaced' })).toBeVisible();

    // Round-trip leaves every score untouched.
    await expect
      .poll(async () => {
        const after = await getState(admin);
        return {
          people: after.people.map((person) => [person.id, person.name, person.email]),
          teams: after.teams.map((entry) => [entry.id, entry.name, entry.memberIds.join(',')]),
          episodes: after.episodes.map((entry) => [entry.id, entry.number, entry.name, entry.playedOn]),
          tasks: after.episodes.flatMap((entry) =>
            entry.tasks.map((task) => [task.id, task.episodeId, task.title]),
          ),
          scores: after.scores
            .map((score) => [score.id, score.episodeId, score.taskId, score.personId, score.teamId, score.points])
            .sort(),
        };
      })
      .toEqual({
        people: before.people.map((person) => [person.id, person.name, person.email]),
        teams: before.teams.map((entry) => [entry.id, entry.name, entry.memberIds.join(',')]),
        episodes: before.episodes.map((entry) => [entry.id, entry.number, entry.name, entry.playedOn]),
        tasks: before.episodes.flatMap((entry) =>
          entry.tasks.map((task) => [task.id, task.episodeId, task.title]),
        ),
        scores: before.scores
          .map((score) => [score.id, score.episodeId, score.taskId, score.personId, score.teamId, score.points])
          .sort(),
      });
  });
});
