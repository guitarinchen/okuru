import { writeFile } from 'node:fs/promises';
import path from 'node:path';
import gifenc from 'gifenc';
import { PNG } from 'pngjs';
import { expect, test, type Page } from '@playwright/test';

const { GIFEncoder, applyPalette, quantize } = gifenc;

// A fixed demo value, not a secret.
const PASSWORD = 'demo-password-123'; // betterleaks:allow
const WRONG = 'not-the-password'; // betterleaks:allow

interface Frame {
  png: Buffer;
  holdMs: number;
}

test('record the demo GIF', async ({ page, browser }) => {
  const frames: Frame[] = [];
  // This machine has no CJK font, so the "日本語" language button would render as boxes.
  const style = 'button.lang{font-size:0}button.lang::after{content:"JA";font-size:.875rem}';
  const snap = async (p: Page, holdMs: number) => {
    await p.addStyleTag({ content: style });
    const png = await p.screenshot();
    if (process.env.DEMO_FRAMES) await writeFile(`${process.env.DEMO_FRAMES}/frame-${frames.length}.png`, png);
    frames.push({ png, holdMs });
  };

  // 1. The sender fills in the form.
  await page.goto('/');
  await page.evaluate(() => localStorage.setItem('okuru.locale', 'en'));
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Send a file' })).toBeVisible();
  await snap(page, 1200);

  await page.setInputFiles('#file', {
    name: 'quarterly-report.pdf',
    mimeType: 'application/pdf',
    buffer: Buffer.alloc(2_400_000, 'okuru'),
  });
  await page.getByLabel('Expires after').selectOption({ label: '3 days' });
  await page.getByLabel('Limit the number of downloads').check();
  await page.getByLabel('Maximum downloads').fill('2');
  await page.getByLabel(/^Password/).fill(PASSWORD);
  await page.getByLabel(/^E-mail me/).fill('me@example.com');
  await snap(page, 2200);

  // 2. Upload; the share and manage links appear.
  await page.getByRole('button', { name: 'Upload' }).click();
  await expect(page.getByRole('heading', { name: 'Uploaded' })).toBeVisible({ timeout: 30_000 });
  await snap(page, 2200);
  const shareUrl = await page.locator('#share').inputValue();
  const manageUrl = await page.locator('#manage').inputValue();

  // 3. The recipient needs the password; a wrong one is rejected, the right one downloads.
  const recipient = await browser.newContext({ locale: 'en-US', viewport: { width: 760, height: 800 } });
  const rp = await recipient.newPage();
  await rp.goto(shareUrl);
  await rp.evaluate(() => localStorage.setItem('okuru.locale', 'en'));
  await rp.reload();
  await expect(rp.getByText('This file is protected by a password.')).toBeVisible();
  await snap(rp, 1800);

  await rp.getByLabel('Password', { exact: true }).fill(WRONG);
  await rp.getByRole('button', { name: 'Download', exact: true }).click();
  await expect(rp.getByRole('alert')).toHaveText('Wrong password.');
  await snap(rp, 1800);

  await rp.getByLabel('Password', { exact: true }).fill(PASSWORD);
  const [download] = await Promise.all([
    rp.waitForEvent('download'),
    rp.getByRole('button', { name: 'Download', exact: true }).click(),
  ]);
  expect(download.suggestedFilename()).toBe('quarterly-report.pdf');
  await expect(rp.getByText('The download has started')).toBeVisible();
  await snap(rp, 2200);
  await recipient.close();

  // 4. The sender sees the history, then deletes the file.
  await page.goto(manageUrl);
  await expect(page.getByText('1 of 2')).toBeVisible();
  await snap(page, 3000);

  page.once('dialog', (d) => d.accept());
  await page.getByRole('button', { name: 'Delete now' }).click();
  await expect(page.getByText('Deleted', { exact: true }).first()).toBeVisible();
  await snap(page, 2200);

  // Encode.
  const first = PNG.sync.read(frames[0]!.png);
  const { width, height } = first;
  const gif = GIFEncoder();
  for (const f of frames) {
    const { data } = PNG.sync.read(f.png);
    const rgba = new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
    const palette = quantize(rgba, 256);
    gif.writeFrame(applyPalette(rgba, palette), width, height, { palette, delay: f.holdMs });
  }
  gif.finish();
  const out = path.resolve(import.meta.dirname, '../../docs/assets/demo.gif');
  await writeFile(out, gif.bytes());
});
