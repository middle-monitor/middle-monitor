import { test, expect, type Page } from '@playwright/test';

// GitHub sign-in ends on /auth/github with a one-time code the page trades for
// the session. These tests stub that exchange: what they protect is where the
// browser ends up, and that the URL chosen on /is-it-down survives the trip.

const USER = {
  id: 7,
  organization_id: 3,
  email: 'octo@example.com',
  name: 'Octo',
  role: 'admin',
  email_verified: true,
  created_at: '2026-12-04T10:00:00Z',
  updated_at: '2026-12-04T10:00:00Z',
};
const ORG = { id: 3, name: 'Octo', slug: 'team-abc123', plan: 'free', created_at: '2026-12-04T10:00:00Z', updated_at: '2026-12-04T10:00:00Z' };

async function stubExchange(page: Page, body: object) {
  await page.route('**/api/v1/auth/github/exchange', (route) => route.fulfill({ json: body }));
  await page.route('**/api/v1/auth/me', (route) =>
    route.fulfill({ json: { user: USER, organization: ORG, organizations: [], is_platform_admin: false } }),
  );
}

test('a new GitHub account lands in its organization and counts as a signup', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { __events: string[]; plausible: (e: string) => void };
    w.__events = [];
    w.plausible = (e) => w.__events.push(e);
  });
  await stubExchange(page, { created: true, user: USER, tokens: { access_token: 'a', refresh_token: 'r', expires_in: 86400 } });

  await page.goto('/auth/github?code=one-time');

  await expect(page).toHaveURL(/\/organizations\/team-abc123/);
  expect(await page.evaluate(() => (window as unknown as { __events: string[] }).__events)).toContain('Signup Complete');
});

// The /is-it-down funnel: the visitor picked a URL, then chose GitHub. The
// email is unknown until GitHub answers, so the URL must still become their check.
test('the URL picked on /is-it-down becomes the first check after a GitHub signup', async ({ page }) => {
  await page.goto('/get-started?monitor=' + encodeURIComponent('https://shop.example.com'));
  const button = page.getByRole('link', { name: 'Continue with GitHub' });
  await expect(button).toHaveAttribute('href', /\/api\/v1\/auth\/github\/start$/);
  // Leaving for GitHub is not part of the test: keep the click, drop the navigation.
  await page.route('**/api/v1/auth/github/start', (route) => route.fulfill({ body: '' }));
  await button.click();

  await stubExchange(page, { created: true, user: USER, tokens: { access_token: 'a', refresh_token: 'r', expires_in: 86400 } });
  const created = page.waitForRequest((r) => r.method() === 'POST' && /\/organizations\/team-abc123\/hosts$/.test(r.url()));
  await page.route('**/api/v1/organizations/team-abc123/hosts', (route) =>
    route.request().method() === 'POST' ? route.fulfill({ json: { id: 9, service: 'shop.example.com' } }) : route.fallback(),
  );
  await page.goto('/auth/github?code=one-time');

  expect((await created).postDataJSON()).toMatchObject({ host: 'shop.example.com' });
});

test('an account with 2FA is asked for its code after GitHub', async ({ page }) => {
  await stubExchange(page, { created: false, mfa_required: true, mfa_token: 'challenge' });

  await page.goto('/auth/github?code=one-time');

  await expect(page).toHaveURL(/\/login$/);
  await expect(page.locator('#mfa-code')).toBeVisible();
});

test('a refused GitHub sign-in explains why on the login page', async ({ page }) => {
  await page.goto('/login?github_error=taken');
  await expect(page.locator('.auth-error')).toContainText('never confirmed');

  await page.goto('/login?github_error=<script>');
  await expect(page.locator('.auth-error')).toContainText('GitHub sign-in failed');
});
