// Markdown, PDF and Word files opened in the app's document viewer, against a real daemon: standalone and in
// the Scope module-federation mount.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { channelWith, archiveChannel, postFiles, type ViewerFile } from './image-viewer';
import { fixture } from './files';
import { BFF, getConfig, openScopeHost } from './scope-host';
import { SESSION_COOKIE, startScopeBff } from './scope-bff';
import { routeUntilClosed } from './route';

const MARKDOWN: ViewerFile = {
  name: 'release-notes.md',
  mimeType: 'text/markdown',
  buffer: Buffer.from('# Release notes\n\nThanks @admin, see #releases.\n\n- **Faster** uploads\n- [Changelog](https://example.com/changelog)\n'),
};
const PDF: ViewerFile = { name: 'handbook.pdf', mimeType: 'application/pdf', buffer: fixture('handbook.pdf') };
const DOCX: ViewerFile = {
  name: 'plan.docx',
  mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  buffer: fixture('plan.docx'),
};
const BROKEN: ViewerFile = { ...DOCX, name: 'broken.docx', buffer: fixture('broken.docx') };
/** A PDF a little over the 25 MB the viewer opens. */
const HUGE: ViewerFile = {
  name: 'scans.pdf',
  mimeType: 'application/pdf',
  buffer: Buffer.concat([fixture('handbook.pdf'), Buffer.alloc(25 * 1024 * 1024 + 1, 0x20)]),
};

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

/** A channel with one message carrying the files, posted by the poster. */
async function channelWithFiles(files: ViewerFile[], body = 'Documents for the review'): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'docs', [reader, poster]);
  channels.push(channel);
  await postFiles(getConfig(), poster, channel, body, files);
  return channel;
}

async function openStandalone(page: Page, channel: string): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const card = (page: Page, name: string) => page.locator('.sf-doc-file').filter({ has: page.locator(`void-file-chip[name="${name}"]`) });
const viewer = (page: Page, name: string) => page.getByRole('dialog', { name });

/** Opens a file with its View button, and checks the viewer's header and Download. */
async function view(page: Page, name: string): Promise<Locator> {
  await card(page, name).getByRole('button', { name: `View ${name}` }).click();
  const dialog = viewer(page, name);
  await expect(dialog).toBeVisible();
  await expect(dialog.locator('.sf-viewer-header')).toContainText(`doc-poster-${test.info().project.name}`);
  await expect(dialog.locator('.sf-viewer-header__file')).toHaveText(name);
  // In a message's gallery the lightbox's Download; in the viewer of an older Scope's Voidable, named for the file.
  await expect(dialog.getByRole('link', { name: /^Download/ })).toBeVisible();
  // As in the image viewer, the focus starts on Close.
  await expect(dialog.getByRole('button', { name: 'Close' })).toBeFocused();
  return dialog;
}

/** Esc closes the viewer, and the focus is back on View. */
async function closeWithEscape(page: Page, name: string): Promise<void> {
  await page.keyboard.press('Escape');
  await expect(viewer(page, name)).toBeHidden();
  await expect
    .poll(() => page.evaluate(() => document.activeElement?.closest('void-button')?.getAttribute('aria-label') ?? null))
    .toBe(`View ${name}`);
}

async function expectMarkdown(page: Page): Promise<void> {
  const dialog = await view(page, MARKDOWN.name);
  await expect(dialog.getByRole('heading', { name: 'Release notes' })).toBeVisible();
  await expect(dialog.locator('strong')).toHaveText('Faster');
  await expect(dialog.getByRole('link', { name: 'Changelog' })).toHaveAttribute('href', 'https://example.com/changelog');
  // The message's own rendering of channels and mentions.
  await expect(dialog.locator('.sf-channel-ref')).toHaveText('#releases');
  await dialog.getByRole('radio', { name: 'Raw' }).click();
  const raw = dialog.locator('pre.sf-doc-raw');
  await expect(raw).toHaveText(MARKDOWN.buffer.toString());
  await expect(dialog.locator('h1, strong')).toHaveCount(0);
  await dialog.getByRole('radio', { name: 'Rendered' }).click();
  await expect(dialog.getByRole('heading', { name: 'Release notes' })).toBeVisible();
  await closeWithEscape(page, MARKDOWN.name);
}

async function expectPdf(page: Page): Promise<void> {
  // The file's name opens it too.
  await card(page, PDF.name).locator('.void-file-chip-name').click();
  const dialog = viewer(page, PDF.name);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByTestId('pdf-page-count')).toHaveText('Page 1 of 3');
  await expect(dialog.locator('.sf-pdf-page')).toHaveCount(3);
  await expect(dialog.locator('.sf-pdf-page[data-page="1"]')).toHaveAttribute('data-rendered', 'true');
  // Drawn, not blank: the title's dark pixels are on the canvas.
  const inked = await dialog.locator('.sf-pdf-page[data-page="1"] canvas').evaluate((c: HTMLCanvasElement) => {
    const data = c.getContext('2d')!.getImageData(0, 0, c.width, Math.floor(c.height / 4)).data;
    let dark = 0;
    for (let i = 0; i < data.length; i += 4) if (data[i]! < 100) dark++;
    return dark;
  });
  expect(inked).toBeGreaterThan(100);
  // In a worker of its own, not the main-thread stand-in for a page that can't start one.
  expect(await page.evaluate(() => 'pdfjsWorker' in globalThis)).toBe(false);

  const zoom = dialog.locator('.sf-doc-toolbar__zoom');
  const pageWidth = () => dialog.locator('.sf-pdf-page').first().evaluate((el) => el.getBoundingClientRect().width);
  // At first the page fits the width, but is never shown larger than 125% of its printed size (8.5 in).
  const first = await pageWidth();
  expect(first).toBeLessThanOrEqual(8.5 * 96 * 1.25 + 1);
  const before = await zoom.textContent();
  await dialog.getByRole('button', { name: 'Zoom in' }).click();
  await expect(zoom).not.toHaveText(before!);
  await expect.poll(pageWidth).toBeGreaterThan(first);
  await dialog.getByRole('button', { name: 'Zoom out' }).click();
  await dialog.getByRole('button', { name: 'Zoom out' }).click();
  await expect.poll(pageWidth).toBeLessThan(first);
  // Fit width: as wide as the pane, less its padding.
  await dialog.getByRole('button', { name: 'Fit width' }).click();
  const room = () => dialog.locator('.sf-pdf').evaluate((el) => el.clientWidth - 32);
  await expect.poll(async () => Math.abs((await pageWidth()) - (await room()))).toBeLessThan(1);

  // Pages are drawn as they come into view.
  await dialog.locator('.sf-pdf-page[data-page="3"]').scrollIntoViewIfNeeded();
  await expect(dialog.getByTestId('pdf-page-count')).toHaveText('Page 3 of 3');
  await expect(dialog.locator('.sf-pdf-page[data-page="3"]')).toHaveAttribute('data-rendered', 'true');

  // Download saves the file under its own name.
  const saved = page.waitForEvent('download');
  await dialog.getByRole('link', { name: /^Download/ }).click();
  expect((await saved).suggestedFilename()).toBe(PDF.name);

  // Opened by its name, the focus goes back to View.
  await closeWithEscape(page, PDF.name);
}

async function expectDocx(page: Page): Promise<void> {
  const dialog = await view(page, DOCX.name);
  await expect(dialog.getByRole('heading', { name: 'Quarterly plan' })).toBeVisible();
  await expect(dialog.getByRole('table')).toContainText('Owner');
  const link = dialog.getByRole('link', { name: 'Read the plan' });
  await expect(link).toHaveAttribute('target', '_blank');
  await expect(link).toHaveAttribute('rel', 'noopener noreferrer');
  // The javascript: link is text only, and nothing runs.
  await expect(dialog.getByText('Click me')).toBeVisible();
  await expect(dialog.getByRole('link', { name: 'Click me' })).toHaveCount(0);
  await expect(dialog.getByText('<script>alert(1)</script> stays text')).toBeVisible();
  await expect(dialog.locator('.sf-doc-docx :is(script, style, iframe)')).toHaveCount(0);
  await expect(dialog.getByRole('img', { name: 'A blue dot' })).toHaveAttribute('src', /^data:image\/png;base64,/);
  // × closes it too.
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toBeHidden();
}

/** The box of the bordered card that shows a document: the file chip, or an element around it that draws the border. */
async function borderedCard(c: Locator) {
  const drawn = await c.evaluate((el) => {
    const chip = el.querySelector('void-file-chip')!;
    return [el, chip]
      .filter((e) => {
        const s = getComputedStyle(e);
        return s.borderTopStyle !== 'none' && parseFloat(s.borderTopWidth) > 0 && s.borderTopColor !== 'rgba(0, 0, 0, 0)';
      })
      .map((e) => {
        const r = e.getBoundingClientRect();
        return { tag: e.localName, left: r.left, top: r.top, right: r.right, bottom: r.bottom };
      });
  });
  expect(drawn, 'one border, not a card in a card').toHaveLength(1);
  return drawn[0]!;
}

/** View and Download are inside the card's border, next to or below the name and not over it. */
async function expectActionsInCard(page: Page, name: string): Promise<void> {
  const c = card(page, name);
  const box = await borderedCard(c);
  const text = (await c.locator('.void-file-chip-text').boundingBox())!;
  for (const action of ['View', 'Download']) {
    const b = (await c.getByRole('button', { name: `${action} ${name}` }).boundingBox())!;
    const where = `${action} of ${name}`;
    expect(b.x, `${where}: left`).toBeGreaterThan(box.left);
    expect(b.y, `${where}: top`).toBeGreaterThan(box.top);
    expect(b.x + b.width, `${where}: right`).toBeLessThan(box.right);
    expect(b.y + b.height, `${where}: bottom`).toBeLessThan(box.bottom);
    expect(b.x >= text.x + text.width || b.y >= text.y + text.height, `${where}: clear of the name`).toBe(true);
  }
}

const NOTES: ViewerFile = { ...MARKDOWN, name: 'meeting-notes.md' };
const LONG: ViewerFile = { ...MARKDOWN, name: 'a-very-long-name-for-the-minutes-of-the-quarterly-planning-meeting.md' };
const SHOTS = process.env.DOC_CARD_SHOTS_DIR;

/** Screenshots of the open viewer for the visual review, in both colour schemes, when DOC_CARD_SHOTS_DIR is set. */
async function shoot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['light', 'dark']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
    }, theme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png` });
  }
}

test.describe('document viewer', () => {
  test('View and Download are inside the card of their file', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 800 });
    await openStandalone(page, await channelWithFiles([MARKDOWN, NOTES, LONG]));
    await expect(card(page, LONG.name).getByRole('button', { name: /^Download / })).toBeVisible();
    // Two cards fit side by side at 1440px also in a wide system font.
    for (const [size, width] of [['desktop', 1440], ['phone', 390], ['narrow', 320]] as const) {
      await page.setViewportSize({ width, height: 800 });
      if (SHOTS) {
        mkdirSync(SHOTS, { recursive: true });
        for (const theme of ['dark', 'light']) {
          await page.evaluate((t) => {
            document.documentElement.dataset.theme = t;
          }, theme);
          await page.mouse.move(0, 0);
          await page.waitForTimeout(400);
          await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${size}-${theme}.png` });
        }
      }
      for (const file of [MARKDOWN, NOTES, LONG]) await expectActionsInCard(page, file.name);
      // No card is wider than the message's files.
      const over = await page.locator('.sf-msg__files').evaluate((el) => el.scrollWidth - el.clientWidth);
      expect(over, `${size}: overflow`).toBeLessThanOrEqual(0);
      if (size === 'desktop') {
        // Side by side, with the same height.
        const [a, b] = [await borderedCard(card(page, MARKDOWN.name)), await borderedCard(card(page, NOTES.name))];
        expect(b.top).toBe(a.top);
        expect(b.left).toBeGreaterThan(a.right);
        // The card ends after its buttons, also with a long name.
        const long = await borderedCard(card(page, LONG.name));
        const last = (await card(page, LONG.name).getByRole('button', { name: /^Download / }).boundingBox())!;
        expect(long.right - (last.x + last.width)).toBeLessThan(20);
      }
    }
  });

  test('opens Markdown, PDF and Word files from a message', async ({ page }) => {
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));
    page.on('dialog', (d) => {
      errors.push(`dialog: ${d.message()}`);
      void d.dismiss();
    });
    await openStandalone(page, await channelWithFiles([MARKDOWN, PDF, DOCX]));
    for (const file of [MARKDOWN, PDF, DOCX]) {
      const c = card(page, file.name);
      await expect(c.getByRole('button', { name: `View ${file.name}` })).toBeVisible();
      await expect(c.getByRole('button', { name: `Download ${file.name}` })).toBeVisible();
    }
    await expectMarkdown(page);
    await expectPdf(page);
    await expectDocx(page);

    // The card's Download saves the file too.
    const saved = page.waitForEvent('download');
    await card(page, DOCX.name).getByRole('button', { name: `Download ${DOCX.name}` }).click();
    expect((await saved).suggestedFilename()).toBe(DOCX.name);
    expect(errors).toEqual([]);
  });

  test('a file over 25 MB can only be downloaded', async ({ page }) => {
    await openStandalone(page, await channelWithFiles([HUGE], 'All the scans'));
    const msg = page.locator('.sf-msg').filter({ hasText: 'All the scans' });
    await expect(msg.getByRole('link', { name: `Download ${HUGE.name}` })).toBeVisible();
    await expect(msg.locator('.sf-doc-file')).toHaveCount(0);
    await expect(msg.getByRole('button', { name: /^View / })).toHaveCount(0);
  });

  test('a Word file that cannot be read says so and offers Download', async ({ page }) => {
    await openStandalone(page, await channelWithFiles([BROKEN], 'Damaged file'));
    const dialog = await view(page, BROKEN.name);
    await expect(dialog.getByRole('alert')).toContainText("This Word file couldn't be shown");
    const saved = page.waitForEvent('download');
    await dialog.locator('.sf-doc-state').getByRole('button', { name: 'Download' }).click();
    expect((await saved).suggestedFilename()).toBe(BROKEN.name);
    await closeWithEscape(page, BROKEN.name);
  });

  for (const oldVoidable of [false, true]) {
    test(`works in the Scope mount (Voidable ${oldVoidable ? 'of an older Scope' : 'of this build'})`, async ({ page }) => {
      const channel = await channelWithFiles([MARKDOWN, PDF, DOCX]);
      const errors = await openScopeHost(page, { token: tokens().reader, channel, oldVoidable });
      await expectMarkdown(page);
      await expectPdf(page);
      await expectDocx(page);
      expect(errors).toEqual([]);
    });
  }

  // Scope answers 401 to a request for a file without its session cookie.
  test('DocumentViewerLoadsMarkdownThroughCookieGatedProxy', async ({ page }) => {
    const file: ViewerFile = { ...MARKDOWN, name: 'design-guide.md', mimeType: 'text/plain' };
    const channel = await channelWithFiles([file]);
    const bff = await startScopeBff(getConfig().daemonAddr);
    try {
      const origin = `http://${bff.addr}`;
      const cookie = { ...SESSION_COOKIE, url: origin, httpOnly: true, sameSite: 'Lax' as const };
      await page.context().addCookies([cookie]);
      const errors = await openScopeHost(page, { addr: bff.addr, token: tokens().reader, channel });
      // Past the host page's own route: the browser asks the server itself, with the cookies the fetch allows.
      await routeUntilClosed(page, `${origin}${BFF}/media/**`, (route) => route.continue());

      const dialog = await view(page, file.name);
      await expect(dialog.getByRole('heading', { name: 'Release notes' })).toBeVisible();
      await expect(dialog.locator('strong')).toHaveText('Faster');
      await expect(dialog.getByRole('alert')).toHaveCount(0);
      expect(bff.mediaStatuses).toEqual([200]);
      await shoot(page, 'markdown');
      await closeWithEscape(page, file.name);

      // Signed out, the file is refused. Try again and Download look alike, and Try again loads it once signed in.
      await page.context().clearCookies();
      await view(page, file.name);
      await expect(dialog.getByRole('alert')).toHaveText("This file couldn't be loaded.");
      expect(bff.mediaStatuses).toEqual([200, 401, 401]);
      const actions = dialog.locator('.sf-doc-state__actions void-button');
      await expect(actions).toHaveText(['Try again', 'Download']);
      const borders = await actions.evaluateAll((els) =>
        els.map((el) => {
          const s = getComputedStyle(el);
          return { style: s.borderTopStyle, width: s.borderTopWidth, color: s.borderTopColor };
        }),
      );
      expect(borders[0]).toEqual(borders[1]);
      expect(borders[0]!.style).toBe('solid');
      expect(parseFloat(borders[0]!.width)).toBeGreaterThan(0);
      expect(borders[0]!.color).not.toBe('rgba(0, 0, 0, 0)');
      await shoot(page, 'failed');
      await page.context().addCookies([cookie]);
      await dialog.getByRole('button', { name: 'Try again' }).click();
      await expect(dialog.getByRole('heading', { name: 'Release notes' })).toBeVisible();
      expect(errors).toEqual([]);
    } finally {
      await page.close();
      await bff.close();
    }
  });
});
