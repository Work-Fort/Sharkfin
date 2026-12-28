// A post's pictures and documents open as one gallery, in posting order, against a real daemon.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { archiveChannel, channelWith, drawnPng, expireFirstDownloadLinks, postFiles, type ViewerFile } from './image-viewer';
import { fixture } from './files';
import { getConfig } from './scope-host';

const MARKDOWN: ViewerFile = {
  name: 'notes.md',
  mimeType: 'text/markdown',
  buffer: Buffer.from('# Gallery notes\n\nA table wider than the window:\n\n| a | b |\n|---|---|\n| 1 | 2 |\n'),
};
const PDF: ViewerFile = { name: 'handbook.pdf', mimeType: 'application/pdf', buffer: fixture('handbook.pdf') };
const DOCX: ViewerFile = {
  name: 'plan.docx',
  mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  buffer: fixture('plan.docx'),
};
const BODY = 'Pictures and documents for the review';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

/** Two pictures and three documents, mixed, in one message. Returns the files in posting order. */
async function postMixed(page: Page): Promise<{ channel: string; files: ViewerFile[] }> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'gallery', [reader, poster]);
  channels.push(channel);
  await page.goto('about:blank');
  const first = await drawnPng(page, 'first.png', 640, 400, 20);
  const second = await drawnPng(page, 'second.png', 400, 640, 200);
  const files = [first, MARKDOWN, second, PDF, DOCX];
  await postFiles(getConfig(), poster, channel, BODY, files);
  return { channel, files };
}

async function openChannel(page: Page, channel: string): Promise<Locator> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  const msg = page.locator('.sf-msg').filter({ hasText: BODY });
  await expect(msg).toBeVisible();
  return msg;
}

const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');

/** The gallery shows the given file of the post, at the given place. */
async function expectShown(page: Page, file: ViewerFile, place: number): Promise<void> {
  const box = lightbox(page);
  await expect(box.locator('.void-lightbox-viewer-count')).toHaveText(`${place} / 5`);
  if (file.mimeType === 'image/png') {
    await expect(box.locator('.void-lightbox-viewer-stage img')).toHaveAttribute('alt', file.name);
    await expect(box.locator('.void-lightbox-viewer-content')).toBeHidden();
  } else {
    // The document's own header: who sent it, and the file.
    await expect(box.locator('.sf-viewer-header__file')).toHaveText(file.name);
    await expect(box.locator('.sf-viewer-header__author')).toHaveText(`doc-poster-${test.info().project.name}`);
  }
}

test.describe('mixed gallery', () => {
  test('pictures and documents of a post are browsed as one gallery, in posting order', async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));
    const { channel, files } = await postMixed(page);
    await expireFirstDownloadLinks(page);
    const msg = await openChannel(page, channel);
    // Nothing of the documents is fetched or drawn before they are shown.
    await expect(page.locator('.sf-doc, .sf-pdf-page')).toHaveCount(0);

    await msg.getByRole('button', { name: `View image: ${files[0]!.name}` }).click();
    await expectShown(page, files[0]!, 1);
    const box = lightbox(page);

    // The on-screen button browses on to the Markdown file.
    await box.getByRole('button', { name: 'Next' }).click();
    await expectShown(page, MARKDOWN, 2);
    await expect(box.getByRole('heading', { name: 'Gallery notes' })).toBeVisible();
    // Only the file on show is loaded.
    await expect(page.locator('.sf-pdf-page')).toHaveCount(0);

    // With the focus outside the content, the arrow keys browse.
    await box.getByRole('button', { name: 'Next' }).focus();
    await page.keyboard.press('ArrowRight');
    await expectShown(page, files[2]!, 3);
    await page.keyboard.press('ArrowRight');
    await expectShown(page, PDF, 4);
    await expect(box.getByTestId('pdf-page-count')).toHaveText('Page 1 of 3');

    // Zoomed in, the PDF is wider than its pane: with the focus in it, the arrow keys scroll it sideways.
    for (let i = 0; i < 4; i++) await box.getByRole('button', { name: 'Zoom in' }).click();
    const scroller = box.locator('.sf-pdf');
    await expect.poll(() => scroller.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    const zoom = await box.locator('.sf-doc-toolbar__zoom').textContent();
    await scroller.focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(() => scroller.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
    await expectShown(page, PDF, 4);

    // Browsing then goes by the buttons.
    await box.getByRole('button', { name: 'Next' }).click();
    await expectShown(page, DOCX, 5);
    await expect(box.getByRole('heading', { name: 'Quarterly plan' })).toBeVisible();
    // The fixture's table has one row, its header; it is shown as written.
    await expect(box.locator('.sf-doc-docx table tr')).toHaveCount(1);
    await expect(box.locator('.sf-doc-docx table tr').first()).toHaveText('OwnerDue');

    // Download saves the document on show under its own name. The first link is about to expire and doesn't work:
    // the page replaces it while the gallery stays open.
    const save = box.getByRole('link', { name: 'Download' });
    await expect(save).toHaveAttribute('href', /disp=attachment&sig=[^&]+$/, { timeout: 25_000 });
    const started = page.waitForEvent('download');
    await save.click();
    const download = await started;
    expect(download.url()).not.toContain('expired=1');
    expect(download.suggestedFilename()).toBe(DOCX.name);
    expect(readFileSync((await download.path())!).equals(DOCX.buffer)).toBe(true);

    // Back to the PDF: it stayed as it was while the gallery was open.
    await box.getByRole('button', { name: 'Previous' }).click();
    await expectShown(page, PDF, 4);
    await expect(box.locator('.sf-doc-toolbar__zoom')).toHaveText(zoom!);

    // Escape closes it, and the focus goes back to the picture it was opened from.
    await page.keyboard.press('Escape');
    await expect(lightbox(page)).toHaveCount(0);
    await expect
      .poll(() => page.evaluate(() => document.activeElement?.closest('void-image')?.querySelector('img')?.alt ?? null))
      .toBe(files[0]!.name);
    expect(errors).toEqual([]);
  });

  test('the bar and the buttons stay in place while browsing, on a wide, a narrow and a short window', async ({ page }) => {
    const { channel, files } = await postMixed(page);
    const msg = await openChannel(page, channel);
    const box = lightbox(page);
    const controls = ['.void-lightbox-viewer-count', '.void-lightbox-viewer-download', '.void-lightbox-viewer-close', '.void-lightbox-viewer-previous', '.void-lightbox-viewer-next'];
    const where = () =>
      box.evaluate(
        (d, sel) =>
          sel.map((s) => {
            const r = d.querySelector(s)!.getBoundingClientRect();
            return `${s} ${Math.round(r.x)},${Math.round(r.y)} ${Math.round(r.width)}x${Math.round(r.height)}`;
          }),
        controls,
      );
    for (const viewport of [{ width: 1280, height: 800 }, { width: 390, height: 844 }, { width: 844, height: 390 }]) {
      await page.setViewportSize(viewport);
      await msg.getByRole('button', { name: `View image: ${files[0]!.name}` }).click();
      await expectShown(page, files[0]!, 1);
      const first = await where();
      for (const [i, file] of files.entries()) {
        if (i === 0) continue;
        await box.getByRole('button', { name: 'Next' }).click();
        await expectShown(page, file, i + 1);
        expect(await where(), `${file.name} at ${viewport.width}x${viewport.height}`).toEqual(first);
      }
      await page.keyboard.press('Escape');
      await expect(lightbox(page)).toHaveCount(0);
    }
  });

  test('both ends of the gallery look alike, over a backdrop that hides the conversation', async ({ page }) => {
    const { channel, files } = await postMixed(page);
    const msg = await openChannel(page, channel);
    const box = lightbox(page);
    const look = (sel: string) =>
      box.locator(sel).evaluate((b) => {
        const s = getComputedStyle(b);
        return { disabled: b.getAttribute('aria-disabled'), color: s.color, border: s.borderColor, fill: s.backgroundColor, opacity: s.opacity };
      });
    /** How opaque the lightbox's backdrop is, from its computed colour. */
    const backdrop = () =>
      box.evaluate((d) => {
        const probe = document.createElement('canvas').getContext('2d')!;
        probe.fillStyle = getComputedStyle(d).backgroundColor;
        probe.fillRect(0, 0, 1, 1);
        return probe.getImageData(0, 0, 1, 1).data[3]! / 255;
      });

    await msg.getByRole('button', { name: `View image: ${files[0]!.name}` }).click();
    await expectShown(page, files[0]!, 1);
    // Close has the focus, as it should; it is not on either end's button.
    await expect(box.getByRole('button', { name: 'Close' })).toBeFocused();
    // The lightbox fades in; read the buttons once it is fully shown.
    await expect.poll(() => box.evaluate((d) => getComputedStyle(d).opacity)).toBe('1');
    const previousAtStart = await look('.void-lightbox-viewer-previous');
    const nextAtStart = await look('.void-lightbox-viewer-next');
    // The sidebar and the messages behind it don't show through (around a disabled button they made it look live).
    expect(await backdrop()).toBeGreaterThanOrEqual(0.9);

    for (let i = 1; i < files.length; i++) await page.keyboard.press('ArrowRight');
    await expectShown(page, files[4]!, 5);
    expect(previousAtStart.disabled).toBe('true');
    expect(nextAtStart.disabled).toBeNull();
    // Once their colours have settled (they change with a short transition), the ends look alike, and so do the live buttons.
    await expect.poll(() => look('.void-lightbox-viewer-next')).toEqual(previousAtStart);
    await expect.poll(() => look('.void-lightbox-viewer-previous')).toEqual(nextAtStart);
    expect(await backdrop()).toBeGreaterThanOrEqual(0.9);
  });

  test("a document's View opens the gallery on it, and closing goes back to View", async ({ page }) => {
    const { channel } = await postMixed(page);
    const msg = await openChannel(page, channel);

    await msg.getByRole('button', { name: `View ${MARKDOWN.name}` }).click();
    await expectShown(page, MARKDOWN, 2);
    await expect(lightbox(page).getByRole('button', { name: 'Close' })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(lightbox(page)).toHaveCount(0);
    await expect
      .poll(() => page.evaluate(() => document.activeElement?.closest('void-button')?.getAttribute('aria-label') ?? null))
      .toBe(`View ${MARKDOWN.name}`);

    // The file's name opens it too, and the focus then goes back to View.
    await msg.locator('.sf-doc-file').filter({ has: page.locator(`void-file-chip[name="${PDF.name}"]`) }).locator('.void-file-chip-name').click();
    await expectShown(page, PDF, 4);
    await lightbox(page).getByRole('button', { name: 'Close' }).click();
    await expect(lightbox(page)).toHaveCount(0);
    await expect
      .poll(() => page.evaluate(() => document.activeElement?.closest('void-button')?.getAttribute('aria-label') ?? null))
      .toBe(`View ${PDF.name}`);
  });
});
