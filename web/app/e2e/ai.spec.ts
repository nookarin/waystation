import { expect, test, type Page, type Route } from '@playwright/test';

const admin = { username: 'alice', role: 'admin' };
const state = (overrides: Record<string, unknown> = {}) => ({
  setup_required: false, registration_mode: 'closed', user: admin, csrf: 'test-csrf', lockers: false, ai: true, ...overrides,
});
const provider = { id: 'p1', name: 'Gaming PC', url: 'http://192.168.1.50:11434', mac: 'aa:bb:cc:dd:ee:ff', created_at: '2026-12-01T00:00:00Z' };

function json(route: Route, body: unknown, status = 200) {
  return route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) });
}

async function setup(page: Page, providers: unknown[] = [provider]) {
  await page.route('**/api/state', (route) => json(route, state()));
  await page.route('**/api/devices', (route) => json(route, []));
  await page.route('**/api/ai/providers', (route) => {
    if (route.request().method() === 'POST') return json(route, { ...provider, id: 'p2', name: 'New PC' }, 201);
    return json(route, providers);
  });
}

test('the AI tab appears for the admin and lists providers', async ({ page }) => {
  await setup(page);
  await page.goto('/#/ai');
  await expect(page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'AI' })).toBeVisible();
  await expect(page.locator('strong', { hasText: 'Gaming PC' })).toBeVisible();
  await expect(page.getByText(/can be woken/)).toBeVisible();
});

test('there is no AI tab when the Station does not offer it', async ({ page }) => {
  await page.route('**/api/state', (route) => json(route, state({ ai: false })));
  await page.route('**/api/devices', (route) => json(route, []));
  await page.goto('/');
  await expect(page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'Devices' })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'AI' })).toHaveCount(0);
});

test('adding a server posts the name, address and MAC', async ({ page }) => {
  await setup(page, []);
  let body: unknown = null;
  await page.route('**/api/ai/providers', async (route) => {
    if (route.request().method() === 'POST') {
      body = route.request().postDataJSON();
      return json(route, { ...provider, id: 'p2', name: 'New PC' }, 201);
    }
    return json(route, []);
  });
  await page.goto('/#/ai');
  await page.getByPlaceholder('Gaming PC').fill('New PC');
  await page.getByPlaceholder('http://192.168.1.50:11434').fill('http://192.168.1.60:11434');
  await page.getByPlaceholder('aa:bb:cc:dd:ee:ff').fill('aa:bb:cc:dd:ee:01');
  await page.getByRole('button', { name: 'Add AI server' }).click();
  await expect.poll(() => body).toEqual({ name: 'New PC', url: 'http://192.168.1.60:11434', mac: 'aa:bb:cc:dd:ee:01' });
});

test('chatting with a sleeping PC wakes it, waits, then streams the reply', async ({ page }) => {
  await setup(page);
  let statusCalls = 0;
  let wakes = 0;
  let chatBody: { model: string; messages: { role: string; content: string }[] } | null = null;
  await page.route('**/api/ai/providers/p1/status', (route) => {
    statusCalls += 1;
    // asleep on the first check, up after the wake packet
    return json(route, wakes === 0 ? { online: false, models: [] } : { online: true, models: ['llama3.2:3b'] });
  });
  await page.route('**/api/ai/providers/p1/wake', (route) => { wakes += 1; return json(route, { sent: 1 }); });
  await page.route('**/api/ai/providers/p1/chat', (route) => {
    chatBody = route.request().postDataJSON();
    return route.fulfill({
      status: 200, contentType: 'application/x-ndjson',
      body: '{"message":{"content":"Hello"}}\n{"message":{"content":" there"},"done":true}\n',
    });
  });

  await page.goto('/#/ai');
  await page.getByRole('button', { name: 'Chat' }).click();
  await page.getByLabel('Message').fill('hi');
  await page.getByRole('button', { name: 'Send' }).click();

  await expect(page.getByText('Waking your PC…')).toBeVisible();
  await expect(page.getByText('Hello there')).toBeVisible({ timeout: 15_000 });
  expect(wakes).toBe(1);
  expect(statusCalls).toBeGreaterThanOrEqual(2);
  expect(chatBody).toEqual({ model: 'llama3.2:3b', messages: [{ role: 'user', content: 'hi' }] });
});

test('a PC without a MAC address that is offline shows a clear message', async ({ page }) => {
  await setup(page, [{ ...provider, mac: '' }]);
  await page.route('**/api/ai/providers/p1/status', (route) => json(route, { online: false, models: [] }));
  await page.goto('/#/ai');
  await page.getByRole('button', { name: 'Chat' }).click();
  await page.getByLabel('Message').fill('hi');
  await page.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByRole('alert')).toContainText('cannot be woken');
});

test('creating an API key shows the secret once and lists it without the secret', async ({ page }) => {
  await setup(page);
  const keys: unknown[] = [];
  let created: unknown = null;
  await page.route('**/api/ai/keys', async (route) => {
    if (route.request().method() === 'POST') {
      created = route.request().postDataJSON();
      const key = { id: 'k1', name: 'phone app', provider_id: 'p1', prefix: 'wsk_AbCd', created_at: '2026-12-16T00:00:00Z' };
      keys.push(key);
      return json(route, { key, secret: 'wsk_AbCdSECRETSECRETSECRETSECRETSECRETSECRETxyz' }, 201);
    }
    return json(route, keys);
  });
  await page.goto('/#/ai');

  await expect(page.getByText('No keys yet.')).toBeVisible();
  await page.getByPlaceholder('phone app').fill('phone app');
  await page.getByRole('button', { name: 'Create API key' }).click();

  await expect(page.getByTestId('new-key')).toHaveText('wsk_AbCdSECRETSECRETSECRETSECRETSECRETSECRETxyz');
  await expect(page.getByText(/not shown again/)).toBeVisible();
  expect(created).toEqual({ name: 'phone app', provider_id: 'p1', expires_days: 0 });
  await expect(page.getByText('wsk_AbCd…')).toBeVisible();

  // After "Done" the secret is gone from the page, and the list never had it.
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByTestId('new-key')).toHaveCount(0);
  await expect(page.locator('body')).not.toContainText('SECRETSECRET');
});

test('revoking a key asks first and then deletes it', async ({ page }) => {
  await setup(page);
  const key = { id: 'k1', name: 'phone app', provider_id: 'p1', prefix: 'wsk_AbCd', created_at: '2026-12-16T00:00:00Z' };
  let deleted = '';
  await page.route('**/api/ai/keys', (route) => json(route, [key]));
  await page.route('**/api/ai/keys/k1', (route) => { deleted = route.request().method(); return json(route, { ok: true }); });
  page.on('dialog', (d) => void d.accept());
  await page.goto('/#/ai');
  await page.getByRole('button', { name: 'Revoke' }).click();
  await expect.poll(() => deleted).toBe('DELETE');
});
