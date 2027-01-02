import { expect, test } from '@playwright/test';

import { enterDemo } from './demo';

// Someone opening the dashboard on a phone wants to know what is broken. The
// desktop tables hid that: the value column sat off screen and failing checks
// stayed wherever the list order put them.
test.use({ viewport: { width: 360, height: 780 } });

test.describe.configure({ timeout: 60_000 });

test('services list shows failing checks first, with their value on screen', async ({ page }) => {
  await enterDemo(page, 'services');

  const failing = page.locator('.services-row-failing').first();
  await expect(failing).toBeInViewport();

  const warning = page.locator('.services-row-warning').first();
  const healthy = page.locator('.services-row-healthy').first();
  const top = async (row: typeof failing) => (await row.boundingBox())!.y;
  expect(await top(failing)).toBeLessThan(await top(warning));
  expect(await top(warning)).toBeLessThan(await top(healthy));

  await expect(healthy.locator('td:nth-last-child(2)')).toBeInViewport({ ratio: 1 });
});

for (const path of ['', 'services', 'hosts', 'hosts/1', 'errors', 'logs', 'traces', 'metrics', 'alerts/incidents', 'alerts/rules']) {
  test(`no sideways scroll on ${path || 'overview'}`, async ({ page }) => {
    await enterDemo(page, path);
    await expect(page.locator('.content-wrapper h1').first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  });
}
