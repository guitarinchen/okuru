import { expect, test } from '@playwright/test';
import { uploadViaUi } from './helpers';

test('the language switch applies everywhere and is remembered', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'ファイルを送る' })).toBeVisible();
  await expect(page.getByText('ファイルを選択')).toBeVisible(); // ブラウザの文言ではなく、自前のボタン

  await page.getByRole('button', { name: 'English' }).click();
  await expect(page.getByRole('heading', { name: 'Send a file' })).toBeVisible();
  await expect(page.getByText('Choose a file')).toBeVisible();
  await expect(page.locator('html')).toHaveAttribute('lang', 'en');

  await page.reload();
  await expect(page.getByRole('heading', { name: 'Send a file' })).toBeVisible();

  // エラーメッセージも翻訳される。
  await page.goto('/s/does-not-exist');
  await expect(page.getByText('This file does not exist. Please check the link.')).toBeVisible();
});

test('invalid input is caught before anything is uploaded', async ({ page }) => {
  await page.goto('/');
  await page.setInputFiles('#file', { name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.from('x') });
  await page.getByLabel(/^パスワード/).fill('short');
  await expect(page.getByText('パスワードは 8 文字以上にしてください。')).toBeVisible();
  await expect(page.getByRole('button', { name: 'アップロード' })).toBeDisabled();
});

test('the layout fits a phone screen', async ({ browser }) => {
  const context = await browser.newContext({ locale: 'ja-JP', viewport: { width: 375, height: 667 } });
  const page = await context.newPage();

  const noHorizontalScroll = () =>
    page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);

  await page.goto('/');
  expect(await noHorizontalScroll()).toBe(true);

  const { manageUrl } = await uploadViaUi(page, {
    name: 'a-rather-long-file-name-that-should-wrap-on-small-screens.txt',
  });
  expect(await noHorizontalScroll()).toBe(true);

  await page.goto(manageUrl);
  await expect(page.getByRole('heading', { name: '管理画面' })).toBeVisible();
  expect(await noHorizontalScroll()).toBe(true);
  await context.close();
});
