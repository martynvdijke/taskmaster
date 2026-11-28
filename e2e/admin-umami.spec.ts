import { test, expect, UMAMI_DEFAULTS, loginUI } from './support';

test.describe('umami analytics settings', () => {
  test('loads the seeded defaults in the console', async ({ page, admin }) => {
    await loginUI(page);

    await expect(page.locator('#umami-enabled')).toBeChecked();
    await expect(page.locator('#umami-url')).toHaveValue(UMAMI_DEFAULTS.trackerUrl);
    await expect(page.locator('#umami-website')).toHaveValue(UMAMI_DEFAULTS.websiteId);
    await expect(page.locator('#umami-admin')).not.toBeChecked();
    await expect(page.locator('#umami-status')).toContainText('Tracking is on');

    const response = await admin.get('/api/admin/umami');
    expect(await response.json()).toEqual(UMAMI_DEFAULTS);
  });

  test('disabling removes the tracker and enabling injects it with the website id', async ({
    page,
    admin,
  }) => {
    // The seeded configuration already tracks the public page.
    const before = await admin.get('/');
    expect(await before.text()).toContain(`data-website-id="${UMAMI_DEFAULTS.websiteId}"`);

    await loginUI(page);
    await page.locator('#umami-enabled').uncheck();
    await page.locator('#umami-submit').click();
    await expect(page.locator('#umami-status')).toContainText('Tracking is off');

    await expect
      .poll(async () => (await (await admin.get('/')).text()).includes('data-website-id'))
      .toBe(false);

    // Enable against a custom tracker and website id.
    const tracker = 'https://analytics.e2e.test';
    const websiteId = 'e2e-website-id';
    await page.locator('#umami-enabled').check();
    await page.locator('#umami-url').fill(tracker);
    await page.locator('#umami-website').fill(websiteId);
    await page.locator('#umami-submit').click();
    await expect(page.locator('#umami-status')).toContainText('Tracking is on');

    await expect
      .poll(async () => {
        const html = await (await admin.get('/')).text();
        return html.includes(`src="${tracker}/script.js"`) &&
          html.includes(`data-website-id="${websiteId}"`);
      })
      .toBe(true);

    const saved = await (await admin.get('/api/admin/umami')).json();
    expect(saved).toEqual({
      enabled: true,
      trackerUrl: tracker,
      websiteId,
      enableAdminTracking: false,
    });
  });
});
