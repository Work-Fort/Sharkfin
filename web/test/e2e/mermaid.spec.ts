// Fenced ```mermaid blocks draw as <void-mermaid> diagrams, loaded only when a message has one.
import { test, expect, type Page } from '@playwright/test';
import { request } from './files';
import { getConfig } from './scope-host';

// Unique per run and browser: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
let channel = '';
let plain = '';

const FLOW = ['flowchart LR', '  A[Visit] --> B{Signed in?}', '  B -->|yes| C[Chat]', '  B -->|no| D[Log in]'].join('\n');
const BROKEN = 'flowchart LR\n  A[Visit --> ((B';
const UNSAFE = 'flowchart LR\n  A --> B\n  style A fill:url(https://example.com/x.png)';

const fence = (lang: string, code: string) => '```' + lang + '\n' + code + '\n```';

test.beforeAll(async ({}, info) => {
  const { adminToken } = getConfig();
  const project = info.project.name;
  channel = `mermaid-${project}-${run}`;
  plain = `mermaid-plain-${project}-${run}`;
  for (const name of [channel, plain]) await request('channel_create', { name, public: true }, adminToken);
  await request('send_message', { channel: plain, body: 'No diagrams here.\n\n' + fence('bash', 'sharkfin watch') }, adminToken);
  await request(
    'send_message',
    { channel, body: 'Here is the login flow:\n\n' + fence('mermaid', FLOW) + '\n\nAnd the command:\n\n' + fence('bash', 'sharkfin watch --once') },
    adminToken,
  );
  await request('send_message', { channel, body: 'This one is broken:\n\n' + fence('mermaid', BROKEN) }, adminToken);
  await request('send_message', { channel, body: 'This one loads an image:\n\n' + fence('mermaid', UNSAFE) }, adminToken);
});

async function open(page: Page, name: string, errors: string[]) {
  const { daemonAddr, adminToken } = getConfig();
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${name}`);
}

const msgWith = (page: Page, text: string) => page.locator('.sf-msg').filter({ hasText: text });

/** Screenshots for the visual review, in both colour schemes, when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  const project = test.info().project.name;
  for (const colorScheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/${name}-${project}-${colorScheme}.png` });
  }
}

test('a channel without diagrams does not load Mermaid', async ({ page }) => {
  const errors: string[] = [];
  const scripts: string[] = [];
  page.on('request', (req) => {
    if (req.resourceType() === 'script') scripts.push(req.url());
  });
  await open(page, plain, errors);
  await expect(msgWith(page, 'No diagrams here.').locator('.void-code-block').first()).toBeVisible();
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => !!customElements.get('void-mermaid'))).toBe(false);
  expect(scripts.filter((url) => /mermaid/i.test(url))).toEqual([]);
  expect(errors).toEqual([]);
});

test('a fenced mermaid block draws a diagram next to prose and a regular code block', async ({ page }) => {
  const errors: string[] = [];
  await open(page, channel, errors);
  const msg = msgWith(page, 'Here is the login flow:');
  const diagram = msg.locator('void-mermaid.void-md__mermaid');
  await expect(diagram).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
  await expect(diagram.locator('[data-void-mermaid="diagram"] svg')).toBeVisible();
  await expect(diagram.locator(':scope > pre')).toBeHidden();
  // The bash fence stays a CodeBlock, and the diagram is not wrapped in one.
  await expect(msg.locator('.void-code-block')).toHaveCount(1);
  await expect(msg.locator('.void-code-block code')).toHaveText('sharkfin watch --once');
  await expect(diagram.locator('xpath=ancestor::void-card')).toHaveCount(0);

  // It fits the message: never wider than the prose it sits in.
  const [box, prose] = await Promise.all([
    diagram.boundingBox(),
    msg.locator('void-prose').first().boundingBox(),
  ]);
  expect(box!.x + box!.width).toBeLessThanOrEqual(prose!.x + prose!.width + 1);
  await msg.evaluate((el) => el.scrollIntoView({ block: 'start' }));
  await shoot(page, 'mermaid-diagram');
  expect(errors).toEqual([]);
});

test('the diagram redraws in the other colour scheme', async ({ page }) => {
  const errors: string[] = [];
  await open(page, channel, errors);
  const diagram = msgWith(page, 'Here is the login flow:').locator('void-mermaid');
  await expect(diagram).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
  const fill = () =>
    diagram.evaluate((el) => {
      const node = el.querySelector('[data-void-mermaid="diagram"] svg .node rect, [data-void-mermaid="diagram"] svg .node polygon');
      return node ? getComputedStyle(node).fill : '';
    });
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
  await expect.poll(fill).not.toBe('');
  const dark = await fill();
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'light'));
  await expect.poll(fill).not.toBe(dark);
  expect(errors).toEqual([]);
});

test('Source shows the code and Copy copies it', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { __copied: string[] };
    w.__copied = [];
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async (text: string) => void w.__copied.push(text) },
    });
  });
  const errors: string[] = [];
  await open(page, channel, errors);
  const diagram = msgWith(page, 'Here is the login flow:').locator('void-mermaid');
  await expect(diagram).toHaveAttribute('state', 'rendered', { timeout: 20_000 });

  const source = diagram.locator('void-mermaid-source-trigger > button');
  await expect(source).toHaveAttribute('aria-pressed', 'false');
  await source.click();
  await expect(source).toHaveAttribute('aria-pressed', 'true');
  await expect(diagram.locator(':scope > pre > code')).toBeVisible();
  await expect(diagram.locator(':scope > pre > code')).toHaveText(FLOW);
  await expect(diagram.locator('[data-void-mermaid="diagram"]')).toBeHidden();
  await diagram.scrollIntoViewIfNeeded();
  await shoot(page, 'mermaid-source');
  await source.click();
  await expect(source).toHaveAttribute('aria-pressed', 'false');
  await expect(diagram.locator('[data-void-mermaid="diagram"] svg')).toBeVisible();

  const copied = diagram.evaluate((el) => new Promise<string>((resolve) => el.addEventListener('void-copy', (e) => resolve((e as CustomEvent<{ value: string }>).detail.value), { once: true })));
  await diagram.locator('void-mermaid-copy > button').click();
  expect(await copied).toBe(FLOW);
  expect(await page.evaluate(() => (window as unknown as { __copied: string[] }).__copied)).toEqual([FLOW]);
  await expect(diagram.locator('void-mermaid-copy')).toHaveAttribute('copied', '');
  expect(errors).toEqual([]);
});

test('broken and unsafe sources show the source and why, and the rest of the channel still draws', async ({ page }) => {
  const errors: string[] = [];
  await open(page, channel, errors);
  const broken = msgWith(page, 'This one is broken:').locator('void-mermaid');
  const unsafe = msgWith(page, 'This one loads an image:').locator('void-mermaid');
  await expect(broken).toHaveAttribute('state', 'error', { timeout: 20_000 });
  await expect(broken.locator(':scope > pre > code')).toBeVisible();
  await expect(broken.locator(':scope > pre > code')).toHaveText(BROKEN);
  await expect(broken.locator('[data-void-mermaid="problem"]')).toHaveText('Could not render this diagram.');
  await expect(unsafe).toHaveAttribute('state', 'error');
  await expect(unsafe.locator('[data-void-mermaid="problem"]')).toHaveText(/not rendered/);
  await expect(unsafe.locator('svg')).toHaveCount(0);
  // The good diagram in the same channel is unaffected.
  await expect(msgWith(page, 'Here is the login flow:').locator('void-mermaid')).toHaveAttribute('state', 'rendered');
  await broken.scrollIntoViewIfNeeded();
  await shoot(page, 'mermaid-error');
  expect(errors).toEqual([]);
});

test('the diagram fits a narrow window', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const errors: string[] = [];
  await open(page, channel, errors);
  const diagram = msgWith(page, 'Here is the login flow:').locator('void-mermaid');
  await expect(diagram).toHaveAttribute('state', 'rendered', { timeout: 20_000 });
  await diagram.scrollIntoViewIfNeeded();
  const box = await diagram.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await shoot(page, 'mermaid-narrow');
  await msgWith(page, 'This one is broken:').locator('void-mermaid').scrollIntoViewIfNeeded();
  await shoot(page, 'mermaid-narrow-error');
  expect(errors).toEqual([]);
});
