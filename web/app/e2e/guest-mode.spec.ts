import { expect, test } from '@playwright/test';

// "Guest mode" is a look-around with sample data. It must never reach the Station.
test('guest mode shows sample pages and sends nothing to the Station', async ({ page }) => {
  const apiCalls: string[] = [];
  await page.route('**/api/**', (route) => {
    const req = route.request();
    apiCalls.push(`${req.method()} ${new URL(req.url()).pathname}`);
    return route.fulfill({
      status: 200, contentType: 'application/json',
      body: JSON.stringify({ setup_required: false, registration_mode: 'closed', csrf: 'x', lockers: false }),
    });
  });
  await page.goto('/');
  await page.getByRole('button', { name: 'Guest mode' }).click();
  await expect(page.getByText(/Guest mode: you are looking at sample data/)).toBeVisible();
  const before = apiCalls.length;

  await expect(page.getByRole('heading', { name: 'Devices' })).toBeVisible();
  await expect(page.locator('strong', { hasText: 'Laptop' })).toBeVisible();

  // Every page opens and shows sample data.
  await page.getByRole('link', { name: 'Lockers' }).click();
  await expect(page.getByText('shopping-list.txt')).toBeVisible();
  await page.getByRole('link', { name: 'AI' }).click();
  await expect(page.locator('strong', { hasText: 'Gaming PC' })).toBeVisible();
  await page.getByRole('link', { name: 'Users' }).click();
  await expect(page.locator('strong', { hasText: 'sam' })).toBeVisible();

  // Actions are switched off: they say so, and still send nothing.
  await page.getByRole('button', { name: 'New invite code' }).click();
  await expect(page.getByRole('alert')).toContainText('Guest mode is view-only');
  await page.getByRole('link', { name: 'Devices' }).click();
  await page.getByRole('button', { name: 'New ticket' }).click();
  await expect(page.getByRole('alert')).toContainText('Guest mode is view-only');

  expect(apiCalls.slice(before)).toEqual([]);

  // Leaving goes back to the sign-in page.
  await page.getByRole('button', { name: 'Exit guest mode' }).click();
  await expect(page.getByRole('button', { name: 'Guest mode' })).toBeVisible();
});
