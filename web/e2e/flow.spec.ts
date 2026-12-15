import { readFile } from 'node:fs/promises';
import { expect, test } from '@playwright/test';
import { uploadViaUi } from './helpers';

// 固定のテスト入力で、シークレットではない。
const PASSWORD = 'e2e-correct-password'; // betterleaks:allow
const WRONG = 'e2e-wrong-password'; // betterleaks:allow

test('upload, download and delete', async ({ page, browser }) => {
  const { shareUrl, manageUrl } = await uploadViaUi(page, {
    name: 'e2e-sample.txt',
    content: 'hello from e2e',
    maxDownloads: 5,
  });

  // 受信者はアカウントを持たず、別のブラウザコンテキストを使う。
  const recipient = await browser.newContext({ locale: 'ja-JP' });
  const rp = await recipient.newPage();
  await rp.goto(shareUrl);
  await expect(rp.getByText('e2e-sample.txt')).toBeVisible();
  const [download] = await Promise.all([
    rp.waitForEvent('download'),
    rp.getByRole('button', { name: 'ダウンロード', exact: true }).click(),
  ]);
  expect(download.suggestedFilename()).toBe('e2e-sample.txt');
  expect(await readFile((await download.path())!, 'utf8')).toBe('hello from e2e');
  await recipient.close();

  // 送信者は管理ページでダウンロードを確認し、ファイルを削除する。
  await page.goto(manageUrl);
  await expect(page.getByText('1 回 / 上限 5 回')).toBeVisible();
  await expect(page.getByRole('listitem').filter({ hasText: 'ダウンロード' })).toHaveCount(1);
  page.once('dialog', (d) => d.accept());
  await page.getByRole('button', { name: '今すぐ削除する' }).click();
  await expect(page.getByText('削除済み')).toBeVisible();

  await page.goto(shareUrl);
  await expect(page.getByRole('heading', { name: 'ダウンロードできません' })).toBeVisible();
  await expect(page.getByText('このファイルは存在しません')).toBeVisible();
});

test('password protection hides the name, rejects wrong passwords and locks after 5 failures', async ({ page }) => {
  const { shareUrl } = await uploadViaUi(page, { name: 'secret-report.txt', password: PASSWORD });

  await page.goto(shareUrl);
  await expect(page.getByText('このファイルはパスワードで保護されています。')).toBeVisible();
  await expect(page.getByText('secret-report.txt')).toHaveCount(0);

  const password = page.getByLabel('パスワード', { exact: true });
  const submit = page.getByRole('button', { name: 'ダウンロード', exact: true });

  for (let i = 1; i <= 4; i++) {
    await password.fill(WRONG);
    await submit.click();
    await expect(page.getByRole('alert')).toHaveText('パスワードが違います。');
  }
  await password.fill(WRONG);
  await submit.click();
  await expect(page.getByRole('alert')).toContainText('ロックされています');
  await expect(page.getByText(/あと .* でもう一度試せます/)).toBeVisible();
  await expect(submit).toBeDisabled();

  // ロックの間、フォームは操作できない。
  await expect(password).toBeDisabled();
});

test('a correct password downloads the file and reveals its name', async ({ page, browser }) => {
  const { shareUrl } = await uploadViaUi(page, {
    name: 'secret-report.txt',
    content: 'top secret',
    password: PASSWORD,
  });

  const recipient = await browser.newContext({ locale: 'ja-JP' });
  const rp = await recipient.newPage();
  await rp.goto(shareUrl);
  await rp.getByLabel('パスワード', { exact: true }).fill(PASSWORD);
  const [download] = await Promise.all([
    rp.waitForEvent('download'),
    rp.getByRole('button', { name: 'ダウンロード', exact: true }).click(),
  ]);
  expect(download.suggestedFilename()).toBe('secret-report.txt');
  expect(await readFile((await download.path())!, 'utf8')).toBe('top secret');
  await recipient.close();
});
