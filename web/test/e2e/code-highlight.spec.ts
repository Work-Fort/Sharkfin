// Fenced code draws as <void-code> and ```diff as <void-diff>, both with syntax colours, in the app of its own and in
// the Scope mount; the highlighter loads only when a message has code.
//
// As in scrollbar-room.spec.ts, Chromium shows its scrollbars here, as overlays: Playwright hides them otherwise.
import { test as base, expect, type Locator, type Page } from '@playwright/test';
import { request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const test = base.extend({
  launchOptions: [
    async ({ launchOptions, browserName }, use) => {
      if (browserName !== 'chromium') return use(launchOptions);
      const args = [...(launchOptions.args ?? []), '--enable-features=CDPScreenshotNewSurface,OverlayScrollbar:mode/overlay'];
      await use({ ...launchOptions, ignoreDefaultArgs: ['--hide-scrollbars'], args });
    },
    { scope: 'worker' },
  ],
});

/** Voidable's --void-scrollbar-room. */
const ROOM = 16;
const run = Date.now().toString(36);
let channel = '';
let plain = '';

const fence = (lang: string, code: string) => '```' + lang + '\n' + code + '\n```';
const GO = [
  '// Greet says hello.',
  'func Greet(name string) error {',
  '\tif name == "" {',
  '\t\treturn errors.New("no name")',
  '\t}',
  '\treturn nil // 42',
  '}',
].join('\n');
const WIDE = `echo first line\necho last line ${'--with-a-long-option=value '.repeat(20)}`;
const PATCH = [
  'diff --git a/pkg/greet.go b/pkg/greet.go',
  'index 1111111..2222222 100644',
  '--- a/pkg/greet.go',
  '+++ b/pkg/greet.go',
  '@@ -8,5 +8,6 @@ package greet',
  ' func Greet(name string) error {',
  '-\treturn errors.New("no name")',
  '+\tif name == "" {',
  '+\t\treturn ErrNoName',
  ' \t}',
  ' \treturn nil',
  ' }',
].join('\n');
const WIDE_PATCH = `--- a/run.sh\n+++ b/run.sh\n@@ -1 +1 @@\n-echo first\n+echo last ${'--with-a-long-option=value '.repeat(20)}`;

test.beforeAll(async ({}, info) => {
  const { adminToken, aliceToken } = getConfig();
  channel = `code-${info.project.name}-${run}`;
  plain = `code-none-${info.project.name}-${run}`;
  for (const name of [channel, plain]) {
    await request('channel_create', { name, public: true }, adminToken);
    await request('channel_join', { channel: name }, aliceToken);
  }
  await request('send_message', { channel: plain, body: 'No blocks here, only `inline code`.' }, adminToken);
  for (const body of [
    'Wide code:\n\n' + fence('sh', WIDE),
    'Wide diff:\n\n' + fence('diff', WIDE_PATCH),
    'Not a diff:\n\n' + fence('diff', 'func main() {\n-a\n+b\n}'),
    'Highlighted code:\n\n' + fence('go', GO) + '\n\nand its change:\n\n' + fence('diff', PATCH),
  ])
    await request('send_message', { channel, body }, adminToken);
});

const row = (page: Page, text: string) => page.locator('.sf-msg').filter({ hasText: text });

async function open(page: Page, name: string): Promise<string[]> {
  const { daemonAddr, aliceToken } = getConfig();
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${aliceToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${name}`);
  return errors;
}

const setTheme = async (page: Page, theme: 'dark' | 'light') => {
  await page.emulateMedia({ colorScheme: theme });
  await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
};

const colour = (el: Locator) => el.first().evaluate((node) => getComputedStyle(node).color);

/** Screenshots for the visual review when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/${name}-${test.info().project.name}-${theme}.png` });
  }
}

/** The coloured words stay on their lines: the code is as tall as its lines of text. */
async function expectLines(code: Locator, source: string): Promise<void> {
  const lines = await code.evaluate((el) => el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight));
  expect(Math.round(lines)).toBe(source.split('\n').length);
}

/** The Go block and its diff are coloured, in both themes, and hold the text as it was sent. */
async function expectHighlighted(page: Page): Promise<void> {
  const msg = row(page, 'Highlighted code:');
  const code = msg.locator('void-code');
  await expect(code.locator('.void-tok-keyword').first()).toHaveText('func', { timeout: 20_000 });
  expect(await code.locator('pre > code').evaluate((el) => el.textContent)).toBe(GO);
  await expectLines(code.locator('pre > code'), GO);

  const diff = msg.locator('void-diff');
  await expect(diff.locator('void-diff-title')).toHaveText('pkg/greet.go');
  await expect(diff.locator('void-diff-line[kind="add"] .void-tok-keyword').first()).toHaveText('if', { timeout: 20_000 });
  await expect(diff.locator('void-diff-line[kind="del"]')).toHaveCount(1);
  await expect(diff.locator('void-diff-line[kind="del"] .void-tok-string').first()).toContainText('no name');

  const seen: string[] = [];
  for (const theme of ['dark', 'light'] as const) {
    await setTheme(page, theme);
    for (const block of [code, diff]) {
      const text = await colour(block);
      await expect.poll(() => colour(block.locator('.void-tok-keyword'))).not.toBe(text);
      expect(await colour(block.locator('.void-tok-string'))).not.toBe(await colour(block.locator('.void-tok-keyword')));
    }
    const fill = (kind: string) =>
      diff.locator(`void-diff-line[kind="${kind}"]`).first().evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(await fill('add')).not.toBe(await fill('del'));
    seen.push(await colour(code.locator('.void-tok-keyword')));
  }
  expect(seen[0], 'the colours follow the theme').not.toBe(seen[1]);
}

test('a channel without code blocks does not load the highlighter', async ({ page }) => {
  const scripts: string[] = [];
  page.on('response', async (res) => {
    if (res.request().resourceType() === 'script') scripts.push(await res.text().catch(() => ''));
  });
  const errors = await open(page, plain);
  await expect(row(page, 'No blocks here').locator('code')).toBeVisible();
  await page.waitForTimeout(500);
  // The symbol under which the highlighter marks the elements it colours.
  const marked = () => page.evaluate(() => Object.hasOwn(customElements.get('void-code')!, Symbol.for('voidable.highlight')));
  expect(await marked()).toBe(false);
  expect(scripts.length).toBeGreaterThan(0);
  await page.goto(page.url().replace(plain, channel));
  await expect.poll(marked).toBe(true);
  expect(errors).toEqual([]);
});

test('code and diff blocks are highlighted in both themes', async ({ page }) => {
  const errors = await open(page, channel);
  await expectHighlighted(page);
  await shoot(page, 'highlight');
  // A snippet with lines no diff has is shown whole, as code.
  const loose = row(page, 'Not a diff:');
  await expect(loose.locator('void-diff')).toHaveCount(0);
  await expect(loose.locator('void-code .void-tok-inserted').first()).toHaveText(/\+/);
  expect(errors).toEqual([]);
});

test('code and diff blocks are highlighted in the Scope mount', async ({ page }) => {
  const errors = await openScopeHost(page, { channel });
  await expectHighlighted(page);
  await shoot(page, 'highlight-scope');
  expect(errors).toEqual([]);
});

test('a Scope host with an older Voidable still shows code and diffs', async ({ page }) => {
  // 0.58.1 has both elements, without the `language` property: the colours come all the same.
  const errors = await openScopeHost(page, { channel, quietGhostVoidable: true });
  await expectHighlighted(page);
  await shoot(page, 'highlight-scope-0.58');
  expect(errors).toEqual([]);
});

test('a Scope host with Voidable 0.28 shows a diff as code', async ({ page }) => {
  const errors = await openScopeHost(page, { channel, oldVoidable: true });
  const msg = row(page, 'Highlighted code:');
  await expect(msg.locator('void-code')).toHaveCount(2);
  await expect(msg.locator('void-diff')).toHaveCount(0);
  await expect(msg.locator('void-code pre > code').first()).toBeVisible();
  expect(await msg.locator('void-code pre > code').nth(1).evaluate((el) => el.textContent)).toBe(PATCH);
  for (const [i, source] of [GO, PATCH].entries()) {
    const code = msg.locator('void-code pre > code').nth(i);
    await expect(code.locator('[class^="void-tok-"]').first()).toBeAttached({ timeout: 20_000 });
    await expectLines(code, source);
  }
  await shoot(page, 'highlight-scope-0.28');
  expect(errors).toEqual([]);
});

test('the copy buttons copy the source without the markup', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { __copied: string[] };
    w.__copied = [];
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async (text: string) => void w.__copied.push(text) },
    });
  });
  await open(page, channel);
  const msg = row(page, 'Highlighted code:');
  await expect(msg.locator('void-code .void-tok-keyword').first()).toBeVisible({ timeout: 20_000 });
  // Both are the same icon button, as far from the right edge of their block.
  const place = (block: string, button: string) =>
    msg.locator(button).evaluate((el, sel) => {
      const [b, r] = [el.getBoundingClientRect(), el.closest(sel)!.getBoundingClientRect()];
      return { width: b.width, height: b.height, end: Math.round(r.right - b.right), colour: getComputedStyle(el).color };
    }, block);
  expect(await place('void-diff', 'void-diff-actions void-button')).toEqual(await place('void-code', 'void-code-copy > button'));
  await msg.locator('void-code-copy > button').click();
  await expect(msg.locator('void-code-copy')).toHaveAttribute('copied', '');
  await msg.locator('void-diff-actions void-button').click();
  await expect(msg.locator('void-diff-actions void-button')).toHaveAttribute('aria-label', 'Copied');
  expect(await page.evaluate(() => (window as unknown as { __copied: string[] }).__copied)).toEqual([GO, PATCH]);
});

for (const { name, text, scroller: css, last: lastCss } of [
  { name: 'code', text: 'Wide code:', scroller: 'void-code > pre', last: 'pre > code' },
  { name: 'diff', text: 'Wide diff:', scroller: 'void-diff-body', last: 'void-diff-line:last-child' },
]) {
  test(`a wide ${name} block scrolls sideways inside its message, clear of the scrollbar`, async ({ page }) => {
    await page.setViewportSize({ width: 800, height: 900 });
    await open(page, channel);
    const scroller = row(page, text).locator(css);
    await expect(row(page, text).locator('[class^="void-tok-"]').first()).toBeAttached({ timeout: 20_000 });
    expect(await scroller.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeGreaterThan(100);
    const room = () =>
      row(page, text).locator(lastCss).evaluate((el, sel) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return el.closest(sel)!.getBoundingClientRect().bottom - range.getBoundingClientRect().bottom;
      }, css.split(' ').pop()!);
    await expect.poll(room, 'room under the last line').toBeGreaterThanOrEqual(ROOM);
    const [block, prose] = await Promise.all([scroller.boundingBox(), row(page, text).locator('void-prose').first().boundingBox()]);
    expect(block!.x + block!.width).toBeLessThanOrEqual(prose!.x + prose!.width + 1);
    await scroller.scrollIntoViewIfNeeded();
    await shoot(page, `highlight-wide-${name}`);
  });
}

test('code and diffs fit a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, channel);
  await expect(row(page, 'Highlighted code:').locator('void-diff .void-tok-keyword').first()).toBeAttached({ timeout: 20_000 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await shoot(page, 'highlight-phone');
});

test('ligatures are off in messages, and a switch turns them on', async ({ page }) => {
  const { adminToken } = getConfig();
  const body = 'Signs: a != b => c, and `a != b => c`\n\n' + fence('js', 'if (a !== b && b >= c) run(() => a);') + '\n\n' + fence('diff', '--- a/x.js\n+++ b/x.js\n@@ -1 +1 @@\n-a != b\n+a !== b');
  await request('send_message', { channel, body }, adminToken);
  await open(page, channel);
  const msg = row(page, 'Signs:');
  const texts = [msg.locator('p').first(), msg.locator('p code').first(), msg.locator('void-code pre > code'), msg.locator('void-diff-line[kind="add"]')];
  const ligatures = (el: Locator) => el.evaluate((node) => getComputedStyle(node).fontVariantLigatures);
  for (const text of texts) await expect.poll(() => ligatures(text)).toBe('none');
  await shoot(page, 'ligatures-off');
  await page.evaluate(() => document.documentElement.setAttribute('data-void-ligatures', 'on'));
  for (const text of texts) await expect.poll(() => ligatures(text)).toBe('normal');
  await shoot(page, 'ligatures-on');
});
