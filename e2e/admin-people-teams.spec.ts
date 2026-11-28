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

  test('edits a person and a team inline through the console', async ({ page, admin }) => {
    const person = await createPerson(admin, 'Edit Before E2E', 'before@e2e.test');
    const second = await createPerson(admin, 'Edit Member E2E');
    const team = await createTeam(admin, 'Edit Team Before E2E', [person.id]);
    await loginUI(page);

    // Person edit: the inline form submits PUT.
    const item = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Edit Before E2E' });
    await expect(item).toBeVisible();
    await item.locator('[data-action="edit-person"]').click();
    await page.locator(`#edit-person-name-${person.id}`).fill('Edit After E2E');
    await page.locator(`#edit-person-email-${person.id}`).fill('after@e2e.test');
    await page
      .locator(`form[data-edit-person="${person.id}"]`)
      .getByRole('button', { name: 'Save changes' })
      .click();

    const refreshedPerson = page
      .locator('#people-list .admin-item--person')
      .filter({ hasText: 'Edit After E2E' });
    await expect(refreshedPerson).toBeVisible();
    await expect(refreshedPerson.locator('.email-badge')).toHaveText('after@e2e.test');

    // Team edit: same PUT path, including membership changes.
    const teamItem = page
      .locator('#teams-list .admin-item--team')
      .filter({ hasText: 'Edit Team Before E2E' });
    await expect(teamItem).toBeVisible();
    await teamItem.locator('[data-action="edit-team"]').click();
    await page.locator(`#edit-team-name-${team.id}`).fill('Edit Team After E2E');
    await page
      .locator(`form[data-edit-team="${team.id}"]`)
      .locator(`input[name="edit-team-member"][value="${second.id}"]`)
      .check();
    await page
      .locator(`form[data-edit-team="${team.id}"]`)
      .getByRole('button', { name: 'Save team' })
      .click();

    const refreshedTeam = page
      .locator('#teams-list .admin-item--team')
      .filter({ hasText: 'Edit Team After E2E' });
    await expect(refreshedTeam).toBeVisible();
    await expect(refreshedTeam).toContainText('2 members');

    const state = await getState(admin);
    const storedPerson = state.people.find((p) => p.id === person.id);
    expect(storedPerson?.name).toBe('Edit After E2E');
    expect(storedPerson?.email).toBe('after@e2e.test');
    const storedTeam = state.teams.find((t) => t.id === team.id);
    expect(storedTeam?.name).toBe('Edit Team After E2E');
    expect([...(storedTeam?.memberIds ?? [])].sort((a, b) => a - b)).toEqual(
      [person.id, second.id].sort((a, b) => a - b),
    );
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

    // GET /api/admin/teams mirrors the people list contract.
    const list = await admin.get('/api/admin/teams');
    expect(list.status()).toBe(200);
    const listed = (await list.json()) as Array<{ id: number; name: string; memberIds: number[] }>;
    const listedTeam = listed.find((entry) => entry.id === team?.id);
    expect(listedTeam?.name).toBe('Roster Team E2E');
    expect([...(listedTeam?.memberIds ?? [])].sort((a, b) => a - b)).toEqual(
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
