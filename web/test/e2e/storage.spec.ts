// The Storage page (/chat/storage): what channels use, the dialogs to clean up and to keep files, and what is left of
// removed files in the conversation. With STORAGE_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { png, post, request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.STORAGE_SHOTS_DIR;
const DESKTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };

const region = (page: Page) => page.getByRole('region', { name: 'Attachment storage' });
const storageItem = (page: Page) => page.locator('.sf-sidebar__storage-item:visible');
const rows = (page: Page) => page.locator('.sf-storage__row');
const summary = (page: Page) => page.locator('[data-part="summary"]');
const dialog = (page: Page, title: string) => page.locator('void-dialog[open]', { hasText: title });
const owner = () => getConfig().superAdminToken;

async function openStandalone(page: Page, path: string, token = owner()) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}${path}`);
}

/** Searches for `channel`, which leaves only its row. */
async function find(page: Page, channel: string): Promise<Locator> {
  await region(page).getByRole('searchbox', { name: 'Search' }).fill(channel);
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page)).toContainText(channel);
  return rows(page);
}

async function choose(page: Page, channel: string, item: string) {
  await page.getByRole('button', { name: `Actions for #${channel}` }).click();
  await page.getByRole('menuitem', { name: item }).click();
}

const setTheme = (page: Page, theme: string) =>
  page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
  }, theme);

/** Pictures of what is on show. */
async function shots(page: Page, name: string, sizes = { desktop: DESKTOP, phone: PHONE }): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(sizes)) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await setTheme(page, theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await setTheme(page, 'dark');
  await page.setViewportSize(before);
}

/** A channel of its own with a picture, a document and an archive in one message. */
async function seed(page: Page, name: string): Promise<string> {
  const channel = `${name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, owner());
  await post(
    channel,
    'Trailer, notes and the build',
    [
      await png(page, 'cover.png', 320, 180),
      { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes '.repeat(400)) },
      { name: 'build.zip', mimeType: 'application/zip', buffer: Buffer.concat([Buffer.from('504b0304', 'hex'), Buffer.alloc(60_000, 7)]) },
    ],
    owner(),
  );
  return channel;
}

for (const host of ['standalone', 'scope'] as const) {
  test(`cleans up a channel, and keeps its messages (${host})`, async ({ page }) => {
    const channel = await seed(page, `storage-${host}`);
    if (host === 'scope') await openScopeHost(page, { token: owner(), channel });
    else await openStandalone(page, `/?channel=${channel}`);
    await expect(page.locator('.sf-msg__files > *')).toHaveCount(3);

    await storageItem(page).click();
    await expect(page).toHaveURL(host === 'scope' ? /\/forts\/home\/chat\/storage$/ : /\/chat\/storage$/);
    const row = await find(page, channel);
    await expect(row.locator('.sf-storage__files')).toContainText('3');
    await expect(row.getByRole('img')).toHaveAccessibleName(/Images .*, Archives .*, Documents /);

    await choose(page, channel, 'Clean up…');
    const prune = dialog(page, 'Clean up files');
    await expect(prune.getByRole('combobox', { name: 'Where' })).toHaveValue(`#${channel}`);
    // Nothing here is older than 90 days.
    await expect(prune).toContainText('No files match these filters.');
    await expect(prune.getByRole('button', { name: 'Remove 0 files' })).toBeDisabled();
    await prune.getByRole('spinbutton', { name: 'Older than' }).fill('');
    await expect(prune).toContainText(/3 files, \d/);
    await prune.getByRole('button', { name: 'Remove 3 files' }).click();
    await expect(prune).toBeHidden();
    await expect(row).toHaveCount(0);
    await expect(region(page)).toContainText(/No channels match this filter\.|No stored files yet\./);

    await page.goBack();
    await expect(page.getByText('Trailer, notes and the build')).toBeVisible();
    await expect(page.locator('.sf-removed-file')).toHaveText(Array(3).fill('[attachment removed]'));
    await expect(page.locator('.sf-msg__files').locator('img, a, void-button, void-file-chip')).toHaveCount(0);
    await page.reload();
    await expect(page.locator('.sf-removed-file')).toHaveCount(3);
  });
}

test('sets how long a channel keeps its files', async ({ page }) => {
  const channel = await seed(page, 'storage-keep');
  await openStandalone(page, '/chat/storage');
  await expect(page).toHaveURL(/\/chat\/storage$/);
  await expect((await find(page, channel)).locator('.sf-storage__time')).toContainText('Forever');
  await choose(page, channel, 'Keep files for…');
  const keep = dialog(page, `Keep files in #${channel}`);
  await expect(keep.getByRole('radio', { name: 'Same as all of Chat Forever' })).toBeChecked();
  await expect(keep.getByRole('button', { name: 'Save' })).toBeDisabled();
  await keep.getByRole('spinbutton').fill('30');
  await expect(keep.getByRole('radio', { name: 'Remove after' })).toBeChecked();
  await keep.getByRole('button', { name: 'Save' }).click();
  await expect(keep).toBeHidden();
  await expect(rows(page).locator('.sf-storage__time')).toContainText('30 days');

  await openScopeHost(page, { token: owner(), channel });
  await storageItem(page).click();
  await find(page, channel);
  await choose(page, channel, 'Keep files for…');
  await expect(keep.getByRole('spinbutton')).toHaveValue('30');
  await keep.getByText('Same as all of Chat').click();
  await keep.getByRole('button', { name: 'Save' }).click();
  await expect(rows(page).locator('.sf-storage__time')).toContainText('Forever');
  await rows(page).getByRole('link').click();
  await expect(page.getByRole('paragraph').filter({ hasText: 'Trailer, notes and the build' })).toBeVisible();
});

test('shows those who may not clean up only what channels use', async ({ page }) => {
  const channel = await seed(page, 'storage-read');
  await openStandalone(page, '/chat/storage', getConfig().statsTokens[test.info().project.name]!.reader);
  await find(page, channel);
  await expect(rows(page).locator('.sf-storage__time')).toContainText('Forever');
  await expect(summary(page)).toContainText('Keep files Forever');
  await expect(page.getByRole('button', { name: /Clean up…|Change…|Actions for/ })).toHaveCount(0);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await region(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
});

// --- the look, with made-up channels ---

const GB = 1e9;
const KINDS = ['VIDEO', 'IMAGE', 'ARCHIVE', 'DOCUMENT', 'AUDIO', 'OTHER'];
const FIRST: [name: string, files: number, days: number, ...gb: number[]][] = [
  ['workfort-design', 812, 0, 3.9, 2.1, 0.3, 0.1],
  ['bolt-bikes', 364, 30, 3.2, 1, 0.6, 0, 0.2],
  ['releases', 148, 365, 0.4, 0, 2.1, 0.1],
  ['voidable', 520, 0, 0.5, 1.2, 0, 0.1],
  ['@Sam Rivera', 97, 0, 0.6, 0.4, 0, 0, 0.2],
  ['general', 241, 0, 0, 0.5, 0, 0.3],
  ['random', 108, 0, 0.2, 0.3],
  ['@Alice', 26, 0, 0, 0.1, 0, 0.1],
];

function keepTime(days: number, source: string) {
  return {
    mode: `ATTACHMENT_RETENTION_MODE_${days ? 'TTL' : 'DISABLED'}`,
    ...(days ? { ttl_seconds: String(days * 86_400) } : {}),
    source: `ATTACHMENT_STORAGE_SCOPE_KIND_${source}`,
  };
}

/** Answers the page's requests with 1,200 channels, or none. */
async function fake(page: Page, { empty = false, rights = true } = {}) {
  const sizes = (gb: number[], files: number) =>
    KINDS.flatMap((kind, i) =>
      gb[i] ? [{ media_kind: `ATTACHMENT_MEDIA_KIND_${kind}`, attachment_count: String(Math.ceil(files / gb.length)), live_bytes: String(Math.round(gb[i] * GB)) }] : [],
    );
  const list: typeof FIRST = empty
    ? []
    : [...FIRST, ...Array.from({ length: 1192 }, (_, i): (typeof FIRST)[number] => [`project-${i + 1}`, 3, 0, 0, 0.0001, 0, 0.00005])];
  const channels = list.map(([name, files, days, ...gb], i) => ({
    channel_uuid: `u-${i}`,
    channel: name.replace('@', ''),
    channel_type: name.startsWith('@') ? 'dm' : 'channel',
    attachment_count: String(files),
    live_bytes: String(Math.round(gb.reduce((a, b) => a + b, 0) * GB)),
    media_kinds: sizes(gb, files),
    can_prune: rights,
    effective_retention: keepTime(days, days ? 'CHANNEL' : 'FORT'),
  }));
  const totals = { total_attachment_count: empty ? '0' : '2316', total_live_bytes: empty ? '0' : String(18.5 * GB) };
  await page.route('**/api/v1/storage/attachments?*', (route) => {
    const from = Number(new URL(route.request().url()).searchParams.get('page_token') ?? 0);
    return route.fulfill({
      json: {
        channels: channels.slice(from, from + 200),
        ...(from + 200 < channels.length ? { next_page_token: String(from + 200) } : {}),
        ...totals,
        total_media_kinds: empty ? [] : sizes([8.8, 5.6, 3, 0.7, 0.4], 2316),
        can_prune_fort: rights,
        fort_effective_retention: keepTime(0, 'FORT'),
      },
    });
  });
  await page.route('**/api/v1/storage/attachments/prune/preview', (route) =>
    route.fulfill({ json: { matching_count: '48', estimated_reclaimable_bytes: String(2.1 * GB), preview_token: 't' } }),
  );
  await page.route('**/api/v1/admin/storage/retention?*', (route) => {
    if (!rights) {
      return route.fulfill({ status: 403, json: { code: 'ATTACHMENT_STORAGE_ERROR_CODE_PERMISSION_DENIED', message: 'no' } });
    }
    const channel = route.request().url().includes('channel_uuid');
    const fort = { mode: 'ATTACHMENT_RETENTION_MODE_DISABLED', revision: '0' };
    return route.fulfill({
      json: channel
        ? { policy: { ...keepTime(30, 'CHANNEL'), revision: '1' }, effective: keepTime(30, 'CHANNEL'), fort_policy: fort }
        : { policy: fort, effective: keepTime(0, 'FORT') },
    });
  });
}

/** It grows a little while it opens. */
const expectWidth = (page: Page, title: string, width: number) =>
  expect.poll(async () => (await page.getByRole('dialog', { name: title }).boundingBox())?.width).toBe(width);

/** Every button and field that is on show is large enough for a thumb. */
async function expectThumbSized(inside: Locator) {
  // The dialog's own close button has a tap area larger than it looks. Dialogs grow a little while they open.
  const small = () =>
    inside.locator('void-button:visible, button:not([part=close]):visible, input:visible, void-multiselect:visible').evaluateAll((all) =>
      all.flatMap((el) => {
        const box = (el.closest('void-button, void-input, void-number-input, void-combobox') ?? el).getBoundingClientRect();
        return box.height >= 43.5 ? [] : [`${el.outerHTML.slice(0, 80)}: ${box.height}`];
      }),
    );
  await expect.poll(small).toEqual([]);
}

test('draws the approved page and dialogs for a thousand channels', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  await fake(page);
  await openStandalone(page, '/chat/storage');
  await expect(summary(page)).toContainText('18.5 GB');
  await expect(rows(page)).toHaveCount(100);
  await expect(rows(page).first()).toContainText('workfort-design');

  const colors = () => summary(page).locator('.sf-storage__part').evaluateAll((all) => all.map((el) => {
    const c = document.createElement('canvas').getContext('2d')!;
    c.fillStyle = getComputedStyle(el).backgroundColor;
    c.fillRect(0, 0, 1, 1);
    return `#${[...c.getImageData(0, 0, 1, 1).data.slice(0, 3)].map((n) => n.toString(16).padStart(2, '0')).join('')}`;
  }));
  await setTheme(page, 'dark');
  expect(await colors()).toEqual(['#338ced', '#e76624', '#00a888', '#d28e05', '#e24d8b']);
  await setTheme(page, 'light');
  expect(await colors()).toEqual(['#257de0', '#f47230', '#00b894', '#f2a600', '#ee7fac']);
  await setTheme(page, 'dark');
  expect((await rows(page).first().boundingBox())!.height).toBe(50);
  expect((await summary(page).locator('.sf-storage__bar').boundingBox())!.height).toBe(14);
  expect((await rows(page).first().locator('.sf-storage__bar').boundingBox())!.height).toBe(8);
  await shots(page, '1-page');

  // The three dots, then both dialogs.
  await page.getByRole('button', { name: 'Actions for #bolt-bikes' }).click();
  await expect(page.getByRole('menuitem')).toHaveText(['Clean up…', 'Keep files for…']);
  const menuRow = async () => (await page.getByRole('menuitem', { name: 'Clean up…' }).boundingBox())!.height;
  const openDots = page.getByRole('button', { name: 'Actions for #bolt-bikes' });
  const fill = (dots: Locator) => dots.evaluate((el) => getComputedStyle(el).backgroundColor);
  await page.mouse.move(0, 0);
  expect(await menuRow()).toBe(44);
  await expect.poll(() => fill(openDots)).not.toBe(await fill(page.getByRole('button', { name: 'Actions for #releases' })));
  await shots(page, '1b-menu', { desktop: DESKTOP });
  await page.getByRole('menuitem', { name: 'Clean up…' }).click();
  const prune = dialog(page, 'Clean up files');
  await expect(prune).toContainText('48 files, 2.1 GB');
  await expect(prune.getByRole('listbox')).toHaveCount(0);
  await expectWidth(page, 'Clean up files', 520);
  await shots(page, '2-clean-up');
  await prune.getByRole('combobox', { name: 'Where' }).click();
  await prune.getByRole('combobox', { name: 'Where' }).fill('project-119');
  await expect(prune.getByRole('option')).toHaveCount(4); // 119, 1190, 1191 and 1192
  await prune.getByRole('option', { name: '#project-1190' }).click();
  await prune.getByRole('combobox', { name: 'File types' }).click();
  await prune.getByRole('option', { name: 'Videos' }).click();
  await prune.getByRole('option', { name: 'Archives' }).click();
  await page.keyboard.press('Escape');
  await expect(prune).toContainText('48 files, 2.1 GB');
  await shots(page, '2b-clean-up-types');
  await prune.getByRole('button', { name: 'Cancel' }).click();
  await expect(prune).toBeHidden();

  await choose(page, 'bolt-bikes', 'Keep files for…');
  const keep = dialog(page, 'Keep files in #bolt-bikes');
  await expect(keep.getByRole('spinbutton')).toHaveValue('30');
  await expectWidth(page, 'Keep files in #bolt-bikes', 520);
  await shots(page, '3-keep');
  await keep.getByText('Forever', { exact: true }).last().click();
  await expect(keep.getByRole('button', { name: 'Save' })).toBeEnabled();
  await page.setViewportSize(PHONE);
  for (const choice of await keep.locator('void-radio').all()) {
    expect((await choice.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  }
  await shots(page, '3b-keep-changed');
  await page.setViewportSize(DESKTOP);
  await keep.getByRole('button', { name: 'Cancel' }).click();
  await expect(keep).toBeHidden();

  await summary(page).getByRole('button', { name: 'Archives' }).click();
  await expect(rows(page)).toHaveCount(3);
  await expect(summary(page).locator('.sf-storage__part')).toHaveCount(5);
  await shots(page, '4-one-type');
  await summary(page).getByRole('button', { name: 'Archives' }).click();
  await expect(rows(page)).toHaveCount(100);

  await page.setViewportSize(PHONE);
  await expect(rows(page).nth(1)).toContainText('Keep 30 days');
  expect(await region(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  await expectThumbSized(page.locator('.sf-storage__header'));
  await expectThumbSized(region(page));
  await page.locator('.sf-storage__header').getByRole('button', { name: 'Clean up…' }).click();
  await expect(prune.getByRole('combobox', { name: 'Where' })).toHaveValue('All channels');
  await expectThumbSized(prune);
});

test('draws an empty page, and one without rights', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  const headerHeights = async () => {
    const heights: number[] = [];
    for (const size of [PHONE, DESKTOP]) {
      await page.setViewportSize(size);
      heights.push((await page.locator('.sf-storage__header').boundingBox())!.height);
    }
    return heights;
  };
  await fake(page);
  await openStandalone(page, '/chat/storage');
  await expect(page.getByRole('button', { name: 'Clean up…' })).toBeVisible();
  const withButton = await headerHeights();
  await page.unrouteAll();
  await fake(page, { empty: true });
  await openStandalone(page, '/chat/storage');
  await expect(region(page)).toContainText('No stored files yet.');
  await expect(page.getByRole('button', { name: 'Change…' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Clean up…' })).toHaveCount(0);
  await expect(region(page).getByRole('searchbox')).toHaveCount(0);
  await shots(page, '5-empty');

  await page.unrouteAll();
  await fake(page, { rights: false });
  await page.reload();
  await expect(rows(page).nth(1)).toContainText('30 days');
  await expect(page.getByRole('button', { name: /Clean up…|Change…|Actions for/ })).toHaveCount(0);
  expect(await headerHeights()).toEqual(withButton);
  await shots(page, '6-no-rights');
});
