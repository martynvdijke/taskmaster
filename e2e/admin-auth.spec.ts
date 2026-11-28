import { test, expect, ADMIN_PASSWORD } from './support';

test.describe('admin authentication', () => {
  test('shows the login view when unauthenticated', async ({ page }) => {
    await page.goto('/admin');

    await expect(page.locator('#login-view')).toBeVisible();
    await expect(page.locator('#console-view')).toBeHidden();
    await expect(page.locator('#login-title')).toHaveText('The control room');
  });

  test('rejects a wrong password and stays logged out', async ({ page }) => {
    await page.goto('/admin');
    await page.locator('#password').fill('definitely-not-the-password');
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page.locator('#login-error')).toBeVisible();
    await expect(page.locator('#login-error')).toContainText('invalid password');
    await expect(page.locator('#login-view')).toBeVisible();
    await expect(page.locator('#console-view')).toBeHidden();

    // The wrong password did not mint a session.
    const session = await page.request.get('/api/admin/session');
    expect((await session.json()).authenticated).toBe(false);
  });

  test('signs in with the correct password, survives a reload and signs out', async ({ page }) => {
    await page.goto('/admin');
    await page.locator('#password').fill(ADMIN_PASSWORD);
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page.locator('#console-view')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Control room' })).toBeVisible();

    // Session survives a full page reload.
    await page.reload();
    await expect(page.locator('#console-view')).toBeVisible();
    await expect(page.locator('#login-view')).toBeHidden();

    // Sign out returns to the login screen.
    await page.locator('#logout-btn').click();
    await expect(page.locator('#login-view')).toBeVisible();
    await expect(page.locator('#console-view')).toBeHidden();

    const session = await page.request.get('/api/admin/session');
    expect((await session.json()).authenticated).toBe(false);
  });

  test('protected admin APIs return 401 without a session', async ({ playwright, baseURL }) => {
    const anon = await playwright.request.newContext({ baseURL });
    try {
      for (const path of ['/api/admin/people', '/api/admin/umami']) {
        const response = await anon.get(path);
        expect(response.status(), path).toBe(401);
        expect(await response.json()).toEqual({ error: 'unauthorized' });
      }

      const write = await anon.post('/api/admin/people', { data: { name: 'Anon E2E' } });
      expect(write.status()).toBe(401);

      const scores = await anon.put('/api/admin/tasks/1/scores', { data: { entries: [] } });
      expect(scores.status()).toBe(401);
    } finally {
      await anon.dispose();
    }
  });
});
