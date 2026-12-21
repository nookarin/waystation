import { expect, test, type Page } from '@playwright/test';

// The sign-in page is enough: the appearance button lives outside the signed-in shell.
async function signInPage(page: Page) {
  await page.route('**/api/state', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ setup_required: false, registration_mode: 'closed', user: null, csrf: 'x', lockers: false }) }));
  await page.goto('/');
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
}

const open = async (page: Page) => {
  await page.getByRole('button', { name: 'Appearance' }).click();
  await expect(page.getByRole('dialog', { name: 'Appearance' })).toBeVisible();
};

// A 64x36 PNG, generated in the page so the test needs no fixture file.
async function makePng(page: Page) {
  const b64 = await page.evaluate(() => {
    const c = document.createElement('canvas');
    c.width = 64; c.height = 36;
    const x = c.getContext('2d')!;
    x.fillStyle = '#ff00aa'; x.fillRect(0, 0, 64, 36);
    return c.toDataURL('image/png').split(',')[1];
  });
  return Buffer.from(b64, 'base64');
}

test('mode and accent color apply immediately and survive a reload', async ({ page }) => {
  await signInPage(page);
  await open(page);

  await page.getByRole('button', { name: 'Dark', exact: true }).click();
  await page.getByRole('button', { name: 'Violet', exact: true }).click();
  const html = page.locator('html');
  await expect(html).toHaveAttribute('data-theme', 'dark');
  expect(await html.evaluate((e) => e.style.getPropertyValue('--accent'))).toBe('#7c4dff');

  await page.reload();
  await expect(html).toHaveAttribute('data-theme', 'dark');
  expect(await html.evaluate((e) => e.style.getPropertyValue('--accent'))).toBe('#7c4dff');

  await open(page);
  await page.getByRole('button', { name: 'Reset' }).click();
  await expect(html).not.toHaveAttribute('data-theme', /.+/);
  expect(await html.evaluate((e) => e.style.getPropertyValue('--accent'))).toBe('');
});

test('a built-in wallpaper is shown and can be removed again', async ({ page }) => {
  await signInPage(page);
  await open(page);
  await page.getByRole('button', { name: 'Fjord sunset' }).click();
  const layer = page.locator('.wallpaper');
  await expect(layer).toHaveCSS('background-image', /wallpapers\/wp14\.jpg/);
  await expect(page.locator('html')).toHaveAttribute('data-wallpaper', '');

  await page.getByRole('button', { name: 'None', exact: true }).click();
  await expect(layer).toHaveCSS('background-image', 'none');
  await expect(page.locator('html')).not.toHaveAttribute('data-wallpaper', '');
});

test('the user can add their own wallpaper, keep it after a reload, and remove it', async ({ page }) => {
  await signInPage(page);
  await open(page);

  await page.locator('#appearance-panel input[type="file"]').setInputFiles({ name: 'my-desk.png', mimeType: 'image/png', buffer: await makePng(page) });
  await expect(page.getByRole('button', { name: 'my-desk (yours)' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.wallpaper')).toHaveCSS('background-image', /^url\("data:image\/jpeg/);

  await page.reload();
  await expect(page.locator('.wallpaper')).toHaveCSS('background-image', /^url\("data:image\/jpeg/);

  await open(page);
  await page.getByRole('button', { name: 'Remove my-desk' }).click();
  await expect(page.getByRole('button', { name: 'my-desk (yours)' })).toHaveCount(0);
  await expect(page.locator('.wallpaper')).toHaveCSS('background-image', 'none');
});

test('rejects a file that is not an image', async ({ page }) => {
  await signInPage(page);
  await open(page);
  await page.locator('#appearance-panel input[type="file"]').setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') });
  await expect(page.getByRole('alert')).toContainText('not an image');
});

test('Escape closes the panel and returns focus to the button', async ({ page }) => {
  await signInPage(page);
  await open(page);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'Appearance' })).toBeHidden();
  await expect(page.getByRole('button', { name: 'Appearance' })).toBeFocused();
});
