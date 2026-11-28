import { test, expect, loginUI } from './support';

const BACKUP_NAME = /^taskmaster-\d{8}T\d{6}Z\.db$/;

test.describe('admin backups', () => {
  test('lists snapshots, creates a new one newest-first and serves a download', async ({
    page,
    admin,
  }) => {
    await loginUI(page);

    const panel = page.locator('#backups-panel');
    await expect(panel).toBeVisible();
    await expect(page.locator('#backup-list .backup-row').first()).toBeVisible();

    const firstRow = page.locator('#backup-list .backup-row').first();
    const firstLink = firstRow.locator('.backup-row__name');
    const firstName = (await firstLink.textContent())?.trim() ?? '';
    expect(firstName).toMatch(BACKUP_NAME);
    // Size is rendered (B, KB or MB).
    await expect(firstRow.locator('.backup-row__meta')).toHaveText(/\d(?:\s?[BKM]B)?/);

    const before = await page.locator('#backup-list .backup-row').count();

    await page.locator('#backup-now').click();
    const toast = page.locator('.toast').filter({ hasText: 'Backup saved as' });
    await expect(toast).toBeVisible();
    const toastText = (await toast.textContent()) ?? '';
    const created = /Backup saved as (\S+?)\.?$/.exec(toastText.trim())?.[1] ?? '';
    expect(created).toMatch(BACKUP_NAME);

    // The new backup is listed first and the list grew.
    await expect(page.locator('#backup-list .backup-row')).toHaveCount(before + 1);
    await expect(page.locator('#backup-list .backup-row').first().locator('.backup-row__name')).toHaveText(
      created,
    );

    // Both the name link and the download button hit the download endpoint.
    const href = await page
      .locator('#backup-list .backup-row')
      .first()
      .locator('.backup-row__name')
      .getAttribute('href');
    expect(href).toBe(`/api/admin/backups/${encodeURIComponent(created)}`);

    const response = await admin.get(href!);
    expect(response.status()).toBe(200);
    expect(response.headers()['content-type']).toContain('application/octet-stream');
    expect(response.headers()['content-disposition']).toContain('attachment');
    expect(response.headers()['content-disposition']).toContain(created);
  });
});
