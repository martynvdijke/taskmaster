import type { APIRequestContext } from '@playwright/test';
import { test, expect, ADMIN_PASSWORD, loginUI } from './support';

async function loginStatus(context: APIRequestContext, password: string): Promise<number> {
  const response = await context.post('/api/admin/login', { data: { password } });
  return response.status();
}

test.describe('admin password', () => {
  test('changing the password retires the old one and accepts the new one', async ({
    page,
    playwright,
    baseURL,
  }) => {
    await loginUI(page);

    const newPassword = 'brand-new-secret-e2e';
    await page.locator('#current-password').fill(ADMIN_PASSWORD);
    await page.locator('#new-password').fill(newPassword);
    await page.locator('#confirm-password').fill(newPassword);
    await page.locator('#password-submit').click();

    await expect(page.locator('#password-status')).toContainText('custom admin password');

    const anon = await playwright.request.newContext({ baseURL });
    try {
      expect(await loginStatus(anon, ADMIN_PASSWORD)).toBe(401);
      expect(await loginStatus(anon, newPassword)).toBe(204);
    } finally {
      await anon.dispose();
    }
  });

  test('the reset path restores the environment password', async ({ page, admin, playwright, baseURL }) => {
    const customPassword = 'custom-reset-secret-e2e';
    const changed = await admin.post('/api/admin/password', {
      data: { currentPassword: ADMIN_PASSWORD, newPassword: customPassword },
    });
    expect(changed.ok()).toBeTruthy();

    // The login screen's reset form asks for the server recovery password and
    // an empty new password restores TM_ADMIN_PASSWORD.
    await page.goto('/admin');
    await expect(page.locator('#login-view')).toBeVisible();
    await page.locator('#reset-toggle').click();
    await expect(page.locator('#reset-form')).toBeVisible();
    await page.locator('#recovery-password').fill(ADMIN_PASSWORD);
    await page.locator('#reset-new-password').fill('');
    await page.locator('#reset-submit').click();

    await expect(page.locator('#console-view')).toBeVisible();
    await expect(page.locator('#password-status')).toContainText('TM_ADMIN_PASSWORD');

    const anon = await playwright.request.newContext({ baseURL });
    try {
      expect(await loginStatus(anon, customPassword)).toBe(401);
      expect(await loginStatus(anon, ADMIN_PASSWORD)).toBe(204);
    } finally {
      await anon.dispose();
    }
  });
});
