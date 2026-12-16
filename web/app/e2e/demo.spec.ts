import { expect, test, type Page, type Route } from '@playwright/test';

const signedOut = (overrides: Record<string, unknown> = {}) => ({
  setup_required: false,
  registration_mode: 'closed',
  user: null,
  csrf: 'test-csrf',
  lockers: true,
  ...overrides,
});

const guest = { username: 'guest-1a2b3c4d5e', role: 'user', guest: true };

function json(route: Route, body: unknown, status = 200) {
  return route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
}

async function mockState(page: Page, initial: unknown) {
  let current = initial;
  await page.route('**/api/state', (route) => json(route, current));
  return { set: (next: unknown) => { current = next; } };
}

test('the sign-in page has no demo button unless the Station turns the demo on', async ({ page }) => {
  await mockState(page, signedOut());
  await page.goto('/');

  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Try the demo' })).toHaveCount(0);
});

test('"Try the demo" signs in as a guest without asking for an account', async ({ page }) => {
  const session = await mockState(page, signedOut({ demo: true }));
  let demoCalls = 0;
  let demoBody: string | null = 'unset';
  await page.route('**/api/demo', async (route) => {
    demoCalls += 1;
    demoBody = route.request().postData();
    session.set(signedOut({ demo: true, user: guest }));
    await json(route, { user: guest, csrf: 'test-csrf' }, 201);
  });
  await page.route('**/api/lockers/files?*', (route) =>
    json(route, { path: '/', usage: { bytes: 0, files: 0 }, entries: [] }),
  );

  await page.goto('/');
  // No credentials are typed anywhere.
  await page.getByRole('button', { name: 'Try the demo' }).click();

  await expect(page.getByText('Demo guest')).toBeVisible();
  await expect(page.getByText(/You are in the demo/)).toBeVisible();
  expect(demoCalls).toBe(1);
  expect(demoBody).toBeNull(); // the request carries no username or password
});

test('a guest sees Lockers only: no Devices, Routes, Users or Settings', async ({ page }) => {
  await mockState(page, signedOut({ demo: true, user: guest }));
  await page.route('**/api/lockers/files?*', (route) =>
    json(route, { path: '/', usage: { bytes: 0, files: 0 }, entries: [] }),
  );
  await page.goto('/');

  const nav = page.getByRole('navigation', { name: 'Pages' });
  await expect(nav.getByRole('link', { name: 'Lockers' })).toBeVisible();
  for (const name of ['Devices', 'Routes', 'Users', 'Settings']) {
    await expect(nav.getByRole('link', { name })).toHaveCount(0);
  }
  await expect(page.getByRole('button', { name: 'Rescan' })).toHaveCount(0);
  await expect(page.getByText(/up to 2 MB each/)).toBeVisible();
});

test('a busy demo shows the server message and stays on sign-in', async ({ page }) => {
  await mockState(page, signedOut({ demo: true }));
  await page.route('**/api/demo', (route) =>
    json(route, { error: 'the demo is busy, try again in a few minutes' }, 503),
  );
  await page.goto('/');

  await page.getByRole('button', { name: 'Try the demo' }).click();
  await expect(page.getByRole('alert')).toHaveText('the demo is busy, try again in a few minutes');
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
});
