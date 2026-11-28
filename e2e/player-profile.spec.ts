import {
  test,
  expect,
  createPerson,
  createEpisode,
  createTask,
  replaceTaskScores,
} from './support';
import type { APIRequestContext } from '@playwright/test';

async function seedProfile(admin: APIRequestContext) {
  const alice = await createPerson(admin, 'Profile Alice E2E');
  const bob = await createPerson(admin, 'Profile Bob E2E');
  const first = await createEpisode(admin, 'Profile Pilot E2E', 1, '2026-03-01');
  const finale = await createEpisode(admin, 'Profile Finale E2E', 2, '2026-03-08');
  const prize = await createTask(admin, first.id, 'Profile Prize E2E');
  const live = await createTask(admin, first.id, 'Profile Live E2E');
  const finalTask = await createTask(admin, finale.id, 'Profile Final E2E');

  await replaceTaskScores(admin, prize.id, [
    { personId: alice.id, points: 8 },
    { personId: bob.id, points: 3 },
  ]);
  await replaceTaskScores(admin, live.id, [
    { personId: alice.id, points: 2 },
    { personId: bob.id, points: 5 },
  ]);
  await replaceTaskScores(admin, finalTask.id, [{ personId: bob.id, points: 7 }]);

  return { alice, bob, prize, live };
}

test.describe('player profiles', () => {
  test('?player deep link opens the profile with rank, records and task picks', async ({
    page,
    admin,
  }) => {
    const { alice } = await seedProfile(admin);

    await page.goto(`/?player=${alice.id}`);

    const dialog = page.locator('#profile-dialog');
    await expect(dialog).toBeVisible();
    await expect(page.locator('#profile-name')).toHaveText('Profile Alice E2E');

    // Rank 2 of 2 with 10 points (Bob has 15).
    await expect(page.locator('.profile__meta')).toContainText('Rank 2 of 2');
    await expect(page.locator('.profile__meta')).toContainText('10 pts');

    const stat = (label: string) =>
      page.locator('.profile__stats > div').filter({ hasText: label }).locator('dd');

    await expect(stat('Episodes scored')).toHaveText('1');
    await expect(stat('Episode wins')).toHaveText('1');
    await expect(stat('Current streak')).toHaveText('0');

    const best = page.locator('.profile__picks .pick').filter({ hasText: 'Best task' });
    const worst = page.locator('.profile__picks .pick').filter({ hasText: 'Worst task' });
    await expect(best.locator('.pick__title')).toHaveText('Profile Prize E2E');
    await expect(best.locator('.pick__points')).toContainText('8');
    await expect(worst.locator('.pick__title')).toHaveText('Profile Live E2E');
    await expect(worst.locator('.pick__points')).toContainText('2');

    // Escape closes the profile and strips the deep-link parameter.
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect
      .poll(() => new URL(page.url()).searchParams.has('player'))
      .toBe(false);
  });

  test('opening from a standings row pushes the URL and closing restores it and focus', async ({
    page,
    admin,
  }) => {
    const { alice } = await seedProfile(admin);

    await page.goto('/');
    const row = page.locator('.rank-list--rich .rank-row').filter({ hasText: 'Profile Alice E2E' });
    await expect(row).toHaveCount(1);
    await row.locator('.row-open').click();

    await expect(page.locator('#profile-dialog')).toBeVisible();
    await expect(page.locator('#profile-name')).toHaveText('Profile Alice E2E');
    await expect(page).toHaveURL(new RegExp(`[?&]player=${alice.id}(?:&|$)`));

    await page.keyboard.press('Escape');
    await expect(page.locator('#profile-dialog')).toBeHidden();
    await expect
      .poll(() => new URL(page.url()).searchParams.has('player'))
      .toBe(false);
    // Focus returns to the standings row that opened the profile.
    await expect
      .poll(() =>
        page.evaluate(() => document.activeElement?.getAttribute('data-profile-person') ?? null),
      )
      .toBe(String(alice.id));
  });
});
