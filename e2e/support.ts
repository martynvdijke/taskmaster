import { test as base, expect, type APIRequestContext, type Page } from '@playwright/test';

/** Must match TM_ADMIN_PASSWORD in e2e/start-server.sh (and the env override). */
export const ADMIN_PASSWORD = process.env.E2E_ADMIN_PASSWORD || 'e2e-secret';

/**
 * The values the store seeds on a fresh database. Tests restore these before
 * each run so a previous test can never leak analytics state into the next.
 */
export const UMAMI_DEFAULTS = {
  enabled: true,
  trackerUrl: 'https://umami.vandijke.xyz',
  websiteId: '726a394e-0afb-4856-b6a1-af5ccb0532a9',
  enableAdminTracking: false,
};

export interface SeedPerson {
  id: number;
  name: string;
  email: string;
  photoUrl?: string;
}

export interface SeedTeam {
  id: number;
  name: string;
  memberIds: number[];
  photoUrl: string;
}

export interface SeedTask {
  id: number;
  episodeId: number;
  title: string;
}

export interface SeedEpisode {
  id: number;
  number: number;
  name: string;
  playedOn: string | null;
  tasks: SeedTask[];
}

export interface PublicState {
  people: SeedPerson[];
  teams: SeedTeam[];
  episodes: SeedEpisode[];
  scores: Array<{
    id: number;
    episodeId: number;
    taskId: number | null;
    personId: number | null;
    teamId: number | null;
    points: number;
  }>;
  leaderboard: {
    individuals: Array<{
      personId: number;
      name: string;
      points: number;
      rank?: number;
      firsts?: number;
      currentStreak?: number;
      episodesScored?: number;
    }>;
    teams: Array<{
      id: number;
      teamId: number;
      name: string;
      memberIds: number[];
      points: number;
      memberPoints: number;
      totalPoints: number;
      rank: number;
      firsts?: number;
      currentStreak?: number;
      episodesScored?: number;
    }>;
  };
  series: Array<{ episodeId: number; number: number; points: Record<string, number> }>;
  episodeDistribution: Array<{ episodeId: number; points: Record<string, number> }>;
  teamEpisodeDistribution: Array<{ episodeId: number; points: Record<string, number> }>;
  taskEpisodeDistribution: Array<{ episodeId: number; points: Record<string, number> }>;
}

/** Deletes every mutable row and restores password + analytics defaults. */
async function resetState(request: APIRequestContext) {
  // A recovery reset both clears the password override and authenticates this
  // request context (the server issues a session cookie on success).
  const reset = await request.post('/api/admin/password/reset', {
    data: { recoveryPassword: ADMIN_PASSWORD, newPassword: '' },
  });
  expect(reset.ok(), 'recovery reset should succeed').toBeTruthy();

  const umami = await request.put('/api/admin/umami', { data: UMAMI_DEFAULTS });
  expect(umami.ok(), 'umami reset should succeed').toBeTruthy();

  // The ranking tie-break is global, so restore the documented default too.
  const ranking = await request.put('/api/admin/ranking', { data: { tieBreak: 'wins' } });
  expect(ranking.ok(), 'ranking reset should succeed').toBeTruthy();

  const stateRes = await request.get('/api/state');
  expect(stateRes.ok()).toBeTruthy();
  const state = (await stateRes.json()) as PublicState;

  for (const episode of state.episodes) {
    await request.delete(`/api/admin/episodes/${episode.id}`);
  }
  for (const team of state.teams) {
    await request.delete(`/api/admin/teams/${team.id}`);
  }
  for (const person of state.people) {
    await request.delete(`/api/admin/people/${person.id}`);
  }
}

/**
 * Fixtures:
 *  - `page` blocks every non-localhost request so the seeded Umami tracker (and
 *    Google Fonts) cannot slow or flake a page load.
 *  - `admin` is an authenticated API context against a freshly reset database,
 *    and the reset runs again on teardown so the suite leaves nothing behind.
 */
export const test = base.extend<{ admin: APIRequestContext }>({
  page: async ({ page }, use) => {
    await page.route('**/*', (route) => {
      const { hostname } = new URL(route.request().url());
      if (hostname === '127.0.0.1' || hostname === 'localhost') {
        return route.continue();
      }
      return route.abort();
    });
    await use(page);
  },
  admin: async ({ playwright, baseURL }, use) => {
    const request = await playwright.request.newContext({ baseURL });
    await resetState(request);
    await use(request);
    await resetState(request);
    await request.dispose();
  },
});

export { expect };

/* ------------------------------------------------------------------ */
/* API helpers                                                        */
/* ------------------------------------------------------------------ */

export async function getState(admin: APIRequestContext): Promise<PublicState> {
  const response = await admin.get('/api/state');
  expect(response.ok()).toBeTruthy();
  return (await response.json()) as PublicState;
}

export async function createPerson(
  admin: APIRequestContext,
  name: string,
  email = '',
): Promise<SeedPerson> {
  const response = await admin.post('/api/admin/people', { data: { name, email } });
  expect(response.status(), `create person ${name}`).toBe(201);
  return (await response.json()) as SeedPerson;
}

export async function createTeam(
  admin: APIRequestContext,
  name: string,
  memberIds: number[],
): Promise<SeedTeam> {
  const response = await admin.post('/api/admin/teams', { data: { name, memberIds } });
  expect(response.status(), `create team ${name}`).toBe(201);
  return (await response.json()) as SeedTeam;
}

export async function createEpisode(
  admin: APIRequestContext,
  name: string,
  number: number,
  playedOn: string | null = null,
): Promise<SeedEpisode> {
  const response = await admin.post('/api/admin/episodes', { data: { name, number, playedOn } });
  expect(response.status(), `create episode ${name}`).toBe(201);
  return (await response.json()) as SeedEpisode;
}

export async function createTask(
  admin: APIRequestContext,
  episodeId: number,
  title: string,
): Promise<SeedTask> {
  const response = await admin.post('/api/admin/tasks', { data: { episodeId, title } });
  expect(response.status(), `create task ${title}`).toBe(201);
  return (await response.json()) as SeedTask;
}

export interface ScoreEntry {
  taskId?: number | null;
  personId?: number | null;
  teamId?: number | null;
  points: number;
}

export async function replaceTaskScores(
  admin: APIRequestContext,
  taskId: number,
  entries: ScoreEntry[],
): Promise<void> {
  const response = await admin.put(`/api/admin/tasks/${taskId}/scores`, { data: { entries } });
  expect(response.ok(), `replace scores for task ${taskId}`).toBeTruthy();
}

export async function replaceEpisodeScores(
  admin: APIRequestContext,
  episodeId: number,
  entries: ScoreEntry[],
): Promise<void> {
  const response = await admin.put(`/api/admin/episodes/${episodeId}/scores`, {
    data: { entries },
  });
  expect(response.ok(), `replace episode scores ${episodeId}`).toBeTruthy();
}

/** Signs in through the real login form and waits for the console. */
export async function loginUI(page: Page, password: string = ADMIN_PASSWORD): Promise<void> {
  await page.goto('/admin');
  await expect(page.locator('#login-view')).toBeVisible();
  await page.locator('#password').fill(password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.locator('#console-view')).toBeVisible();
}

/** Clicks the app's own confirmation dialog. */
export async function confirmDialog(page: Page): Promise<void> {
  const dialog = page.locator('#confirm-dialog');
  await expect(dialog).toBeVisible();
  await dialog.locator('#confirm-ok').click();
  await expect(dialog).not.toBeVisible();
}

/** Waits until the public state satisfies `predicate` (uses expect.poll). */
export async function waitForState(
  admin: APIRequestContext,
  predicate: (state: PublicState) => boolean,
): Promise<void> {
  await expect
    .poll(async () => predicate(await getState(admin)), { timeout: 10_000 })
    .toBe(true);
}
