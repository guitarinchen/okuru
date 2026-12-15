import { expect, type Page } from '@playwright/test';

export interface Uploaded {
  shareUrl: string;
  manageUrl: string;
}

export interface UploadOptions {
  name?: string;
  content?: string;
  password?: string;
  maxDownloads?: number;
}

/** UI からファイルをアップロードし、結果画面に表示されたリンクを返す。 */
export async function uploadViaUi(page: Page, opts: UploadOptions = {}): Promise<Uploaded> {
  await page.goto('/');
  await page.setInputFiles('#file', {
    name: opts.name ?? 'e2e-sample.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from(opts.content ?? 'hello from e2e'),
  });
  if (opts.maxDownloads !== undefined) {
    await page.getByLabel('ダウンロード回数を制限する').check();
    await page.getByLabel('最大ダウンロード回数').fill(String(opts.maxDownloads));
  }
  if (opts.password) await page.getByLabel(/^パスワード/).fill(opts.password);
  await page.getByRole('button', { name: 'アップロード' }).click();
  await expect(page.getByRole('heading', { name: 'アップロードしました' })).toBeVisible({ timeout: 30_000 });
  return {
    shareUrl: await page.locator('#share').inputValue(),
    manageUrl: await page.locator('#manage').inputValue(),
  };
}
