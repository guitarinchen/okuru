import { readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import gifenc from 'gifenc';
import { PNG } from 'pngjs';
import { expect, test, type BrowserContext, type Page } from '@playwright/test';

const { GIFEncoder, applyPalette, quantize } = gifenc;

// 固定のデモ用の値で、シークレットではない。
const PASSWORD = 'demo-password-123'; // betterleaks:allow
const WRONG = 'not-the-password'; // betterleaks:allow

const VIEWPORT = { width: 760, height: 800 };

// スクリプトが UI から読み取る、または UI に入力する内容を言語別にまとめたもの。
const texts = {
  en: {
    locale: 'en-US',
    gif: 'demo.gif',
    sendHeading: 'Send a file',
    expires: 'Expires after',
    threeDays: '3 days',
    limit: 'Limit the number of downloads',
    maxDownloads: 'Maximum downloads',
    password: /^Password/,
    notify: /^E-mail me/,
    upload: 'Upload',
    uploaded: 'Uploaded',
    protectedText: 'This file is protected by a password.',
    passwordExact: 'Password',
    download: 'Download',
    wrong: 'Wrong password.',
    started: 'The download has started',
    count: '1 of 2',
    delete: 'Delete now',
    deleted: 'Deleted',
  },
  ja: {
    locale: 'ja-JP',
    gif: 'demo.ja.gif',
    sendHeading: 'ファイルを送る',
    expires: '有効期限',
    threeDays: '3 日',
    limit: 'ダウンロード回数を制限する',
    maxDownloads: '最大ダウンロード回数',
    password: /^パスワード/,
    notify: /^ダウンロード通知/,
    upload: 'アップロード',
    uploaded: 'アップロードしました',
    protectedText: 'このファイルはパスワードで保護されています。',
    passwordExact: 'パスワード',
    download: 'ダウンロード',
    wrong: 'パスワードが違います。',
    started: 'ダウンロードを開始しました',
    count: '1 回 / 上限 2 回',
    delete: '今すぐ削除する',
    deleted: '削除済み',
  },
} as const;

type Lang = keyof typeof texts;

const fontDir = path.resolve(import.meta.dirname, '../node_modules/@fontsource/noto-sans-jp');

// この環境には CJK フォントがない。日本語の GIF が豆腐にならないよう、すべてのページに
// Noto Sans JP(node_modules 由来)を配信する。app.css のフォント指定には 'Noto Sans JP' が既にある。
async function provideFonts(context: BrowserContext) {
  await context.route('**/__fonts/**', async (route) => {
    const file = path.basename(new URL(route.request().url()).pathname);
    await route.fulfill({ body: await readFile(path.join(fontDir, 'files', file)), contentType: 'font/woff2' });
  });
}

async function fontCss(): Promise<string> {
  const css = await Promise.all([400, 600, 700].map((w) => readFile(path.join(fontDir, `${w}.css`), 'utf8')));
  return css.join('\n').replaceAll('url(./files/', 'url(/__fonts/');
}

for (const lang of Object.keys(texts) as Lang[]) {
  test(`record the ${lang} demo GIF`, async ({ page, browser }) => {
    const tx = texts[lang];
    const css = await fontCss();
    await provideFonts(page.context());
    await page.setViewportSize(VIEWPORT);

    const frames: { png: Buffer; holdMs: number }[] = [];
    const snap = async (p: Page, holdMs: number) => {
      await p.addStyleTag({ content: css });
      await p.evaluate(() => document.fonts.ready);
      const png = await p.screenshot();
      if (process.env.DEMO_FRAMES) await writeFile(`${process.env.DEMO_FRAMES}/${lang}-${frames.length}.png`, png);
      frames.push({ png, holdMs });
    };
    const setLocale = async (p: Page) => {
      await p.evaluate((l) => localStorage.setItem('okuru.locale', l), lang);
      await p.reload();
    };

    // 1. 送信者がフォームに入力する。
    await page.goto('/');
    await setLocale(page);
    await expect(page.getByRole('heading', { name: tx.sendHeading })).toBeVisible();
    await snap(page, 1200);

    await page.setInputFiles('#file', {
      name: 'quarterly-report.pdf',
      mimeType: 'application/pdf',
      buffer: Buffer.alloc(2_400_000, 'okuru'),
    });
    await page.getByLabel(tx.expires).selectOption({ label: tx.threeDays });
    await page.getByLabel(tx.limit).check();
    await page.getByLabel(tx.maxDownloads).fill('2');
    await page.getByLabel(tx.password).fill(PASSWORD);
    await page.getByLabel(tx.notify).fill('me@example.com');
    await snap(page, 2200);

    // 2. アップロードすると、共有リンクと管理リンクが表示される。
    await page.getByRole('button', { name: tx.upload }).click();
    await expect(page.getByRole('heading', { name: tx.uploaded })).toBeVisible({ timeout: 30_000 });
    await snap(page, 2200);
    const shareUrl = await page.locator('#share').inputValue();
    const manageUrl = await page.locator('#manage').inputValue();

    // 3. 受信者はパスワードが必要。誤ったものは拒否され、正しいものでダウンロードできる。
    const recipient = await browser.newContext({ locale: tx.locale, viewport: VIEWPORT });
    await provideFonts(recipient);
    const rp = await recipient.newPage();
    await rp.goto(shareUrl);
    await setLocale(rp);
    await expect(rp.getByText(tx.protectedText)).toBeVisible();
    await snap(rp, 1800);

    await rp.getByLabel(tx.passwordExact, { exact: true }).fill(WRONG);
    await rp.getByRole('button', { name: tx.download, exact: true }).click();
    await expect(rp.getByRole('alert')).toHaveText(tx.wrong);
    await snap(rp, 1800);

    await rp.getByLabel(tx.passwordExact, { exact: true }).fill(PASSWORD);
    const [download] = await Promise.all([
      rp.waitForEvent('download'),
      rp.getByRole('button', { name: tx.download, exact: true }).click(),
    ]);
    expect(download.suggestedFilename()).toBe('quarterly-report.pdf');
    await expect(rp.getByText(tx.started)).toBeVisible();
    await snap(rp, 2200);
    await recipient.close();

    // 4. 送信者が履歴を確認し、ファイルを削除する。
    await page.goto(manageUrl);
    await expect(page.getByText(tx.count)).toBeVisible();
    await snap(page, 3000);

    page.once('dialog', (d) => d.accept());
    await page.getByRole('button', { name: tx.delete }).click();
    await expect(page.getByText(tx.deleted, { exact: true }).first()).toBeVisible();
    await snap(page, 2200);

    // エンコードする。
    const { width, height } = PNG.sync.read(frames[0]!.png);
    const gif = GIFEncoder();
    for (const f of frames) {
      const { data } = PNG.sync.read(f.png);
      const rgba = new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
      const palette = quantize(rgba, 256);
      gif.writeFrame(applyPalette(rgba, palette), width, height, { palette, delay: f.holdMs });
    }
    gif.finish();
    await writeFile(path.resolve(import.meta.dirname, '../../docs/assets', tx.gif), gif.bytes());
  });
}
