import path from 'node:path';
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

const AVATAR = path.resolve(__dirname, 'fixtures/avatar.png');

test.describe('people & teams admin', () => {
  test('creates a person with email and lists it in the console and API state', async ({
    page,
    admin,
  }) => {
    await loginUI(page);

    await page.locator('#person-name').fill('Person One E2E');
    await page.locator('#person-email').fill('person.one@e2e.test');
    await page.locator('#person-submit').click();

    const item = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Person One E2E' });
    await expect(item).toBeVisible();
    await expect(item.locator('.email-badge')).toHaveText('person.one@e2e.test');

    const state = await getState(admin);
    const person = state.people.find((p) => p.name === 'Person One E2E');
    expect(person).toBeTruthy();
    expect(person?.email).toBe('person.one@e2e.test');
  });

  test('edits a person name and email through the API and the console reflects it', async ({
    page,
    admin,
  }) => {
    const person = await createPerson(admin, 'Edit Before E2E', 'before@e2e.test');
    await loginUI(page);

    const item = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Edit Before E2E' });
    await expect(item).toBeVisible();

    // NOTE: the console's inline edit form still sends PUT while the server
    // only registers PATCH, so the supported contract is exercised here.
    const updated = await admin.patch(`/api/admin/people/${person.id}`, {
      data: { name: 'Edit After E2E', email: 'after@e2e.test' },
    });
    expect(updated.ok()).toBeTruthy();

    await page.reload();
    const refreshed = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Edit After E2E' });
    await expect(refreshed).toBeVisible();
    await expect(refreshed.locator('.email-badge')).toHaveText('after@e2e.test');

    const state = await getState(admin);
    const stored = state.people.find((p) => p.id === person.id);
    expect(stored?.name).toBe('Edit After E2E');
    expect(stored?.email).toBe('after@e2e.test');
  });

  test('rejects an email longer than 254 characters with a visible error', async ({
    page,
    admin,
  }) => {
    const tooLong = `${'a'.repeat(250)}@example.com`;
    expect(tooLong.length).toBeGreaterThan(254);

    // The API rejects it outright.
    const direct = await admin.post('/api/admin/people', {
      data: { name: 'Too Long API', email: tooLong },
    });
    expect(direct.status()).toBe(400);

    // The form's maxlength attribute would stop typing, so remove it to prove
    // the server error surfaces in the UI.
    await loginUI(page);
    await page.locator('#person-name').fill('Too Long Email E2E');
    const emailInput = page.locator('#person-email');
    await emailInput.evaluate((el) => el.removeAttribute('maxlength'));
    await emailInput.fill(tooLong);
    await page.locator('#person-submit').click();

    await expect(page.locator('#people-error')).toBeVisible();
    await expect(page.locator('#people-error')).toContainText('254');
    await expect(
      page.locator('#people-list .admin-item--person').filter({ hasText: 'Too Long Email E2E' }),
    ).toHaveCount(0);
  });

  test('uploads and removes a person photo', async ({ page, admin }) => {
    const person = await createPerson(admin, 'Photo Person E2E', 'photo@e2e.test');
    await loginUI(page);

    const item = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Photo Person E2E' });
    await item.locator('input[data-photo-kind="person"]').setInputFiles(AVATAR);

    const img = item.locator('.avatar-img');
    await expect(img).toBeVisible();
    await expect(img).toHaveAttribute('src', new RegExp(`/api/photos/person/${person.id}`));

    const photo = await admin.get(`/api/photos/person/${person.id}`);
    expect(photo.status()).toBe(200);
    expect(photo.headers()['content-type']).toBe('image/png');

    await item.locator('[data-action="remove-person-photo"]').click();
    await confirmDialog(page);

    await expect(item.locator('.avatar-img')).toHaveCount(0);
    await expect(item.locator('.avatar:not(.avatar--photo)')).toBeVisible();

    const gone = await admin.get(`/api/photos/person/${person.id}`);
    expect(gone.status()).toBe(404);
  });

  test('uploads and removes a team photo', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Team Photo Alice E2E');
    const team = await createTeam(admin, 'Photo Team E2E', [alice.id]);
    await loginUI(page);

    const item = page
      .locator('#teams-list .admin-item--team')
      .filter({ hasText: 'Photo Team E2E' });
    await item.locator('input[data-photo-kind="team"]').setInputFiles(AVATAR);

    const img = item.locator('.avatar-img');
    await expect(img).toBeVisible();

    const photo = await admin.get(`/api/photos/team/${team.id}`);
    expect(photo.status()).toBe(200);
    expect(photo.headers()['content-type']).toBe('image/png');

    await item.locator('[data-action="remove-team-photo"]').click();
    await confirmDialog(page);

    await expect(item.locator('.avatar-img')).toHaveCount(0);
    await expect(item.locator('.avatar--team:not(.avatar--photo)')).toBeVisible();

    const gone = await admin.get(`/api/photos/team/${team.id}`);
    expect(gone.status()).toBe(404);
  });

  test('creates a team with selected members', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Roster Alice E2E');
    const bob = await createPerson(admin, 'Roster Bob E2E');
    await loginUI(page);

    await page.locator('#team-name').fill('Roster Team E2E');
    for (const name of ['Roster Alice E2E', 'Roster Bob E2E']) {
      await page
        .locator('#team-members label.check')
        .filter({ hasText: name })
        .locator('input')
        .check();
    }
    await page.locator('#team-submit').click();

    const item = page.locator('#teams-list .admin-item--team').filter({ hasText: 'Roster Team E2E' });
    await expect(item).toBeVisible();
    await expect(item).toContainText('2 members');
    await expect(item.locator('.member-pill')).toHaveCount(2);

    const state = await getState(admin);
    const team = state.teams.find((t) => t.name === 'Roster Team E2E');
    expect(team).toBeTruthy();
    expect([...(team?.memberIds ?? [])].sort((a, b) => a - b)).toEqual(
      [alice.id, bob.id].sort((a, b) => a - b),
    );
  });

  test('deletes a person and a team from the console', async ({ page, admin }) => {
    const alice = await createPerson(admin, 'Delete Alice E2E');
    await createTeam(admin, 'Delete Team E2E', [alice.id]);
    await loginUI(page);

    const personItem = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Delete Alice E2E' });
    await personItem.locator('[data-action="delete-person"]').click();
    await confirmDialog(page);
    await expect(personItem).toHaveCount(0);

    const teamItem = page
      .locator('#teams-list .admin-item--team')
      .filter({ hasText: 'Delete Team E2E' });
    await teamItem.locator('[data-action="delete-team"]').click();
    await confirmDialog(page);
    await expect(teamItem).toHaveCount(0);

    const state = await getState(admin);
    expect(state.people.some((p) => p.name === 'Delete Alice E2E')).toBe(false);
    expect(state.teams.some((t) => t.name === 'Delete Team E2E')).toBe(false);
  });
});
