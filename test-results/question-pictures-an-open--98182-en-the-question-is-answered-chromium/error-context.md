# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: question.spec.ts >> pictures: an open viewer does not flash on live updates, nor when the question is answered
- Location: web/test/e2e/question.spec.ts:340:1

# Error details

```
Error: expect(locator).toBeVisible() failed

Locator: locator('void-compose-input')
Expected: visible
Timeout: 5000ms
Error: element(s) not found

Call log:
  - Expect "toBeVisible" locator('void-compose-input') with timeout 5000ms
  - waiting for locator('void-compose-input')

```

```yaml
- link "sounds/":
  - /url: sounds/
```

# Test source

```ts
  1   | // Questions in chat (A2UI cards), against a real daemon: answer, lock, read-only, live update, pictures.
  2   | import { test, expect, type Locator, type Page } from '@playwright/test';
  3   | import { mkdirSync, readFileSync } from 'fs';
  4   | import { getConfig, openScopeHost } from './scope-host';
  5   | import { imageLoaded, png, request } from './files';
  6   | 
  7   | const tokens = () => getConfig().askTokens[test.info().project.name]!;
  8   | const SHOTS = process.env.QUESTION_SHOTS_DIR;
  9   | 
  10  | const created: string[] = [];
  11  | async function newChannel(): Promise<string> {
  12  |   const name = `ask-${Date.now().toString(36)}-${created.length}`;
  13  |   await request('channel_create', { name, public: true }, getConfig().adminToken);
  14  |   for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  15  |   created.push(name);
  16  |   return name;
  17  | }
  18  | test.afterAll(async () => {
  19  |   for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
  20  | });
  21  | 
  22  | const user = (role: 'answerer' | 'bystander') => `${role}-${test.info().project.name}`;
  23  | 
  24  | async function ask(channel: string, d: Record<string, unknown>): Promise<{ id: number }> {
  25  |   return request('ask', { channel, ...d }, tokens().asker);
  26  | }
  27  | 
  28  | async function open(page: Page, channel: string, token: string): Promise<void> {
  29  |   const { daemonAddr } = getConfig();
  30  |   await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  31  |   await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
> 32  |   await expect(page.locator('void-compose-input')).toBeVisible();
      |                                                    ^ Error: expect(locator).toBeVisible() failed
  33  | }
  34  | 
  35  | const card = (page: Page) => page.locator('.sf-question').last();
  36  | const option = (page: Page, name: string) => card(page).getByRole('button', { name });
  37  | 
  38  | /** The colour at the middle of a picture, as it is drawn on screen. */
  39  | async function centreColour(page: Page, img: Locator): Promise<number[]> {
  40  |   return page.evaluate(async (data) => {
  41  |     const bitmap = await createImageBitmap(await (await fetch(`data:image/png;base64,${data}`)).blob());
  42  |     const ctx = new OffscreenCanvas(bitmap.width, bitmap.height).getContext('2d')!;
  43  |     ctx.drawImage(bitmap, 0, 0);
  44  |     return [...ctx.getImageData(bitmap.width / 2, bitmap.height / 2, 1, 1).data].slice(0, 3);
  45  |   }, (await img.screenshot()).toString('base64'));
  46  | }
  47  | 
  48  | /** Waits until no transition is running (theme colours, a row's hover background fading out). */
  49  | async function settled(page: Page): Promise<void> {
  50  |   await page.evaluate(async () => {
  51  |     await new Promise(requestAnimationFrame);
  52  |     const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
  53  |     await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  54  |   });
  55  | }
  56  | 
  57  | async function shot(page: Page, name: string, target?: Locator): Promise<void> {
  58  |   if (!SHOTS) return;
  59  |   mkdirSync(SHOTS, { recursive: true });
  60  |   const size = page.viewportSize()!;
  61  |   // The pointer off the card: no row in its hover colour.
  62  |   await page.mouse.move(0, 0);
  63  |   for (const theme of ['dark', 'light']) {
  64  |     await page.evaluate((t) => {
  65  |       document.documentElement.dataset.theme = t;
  66  |       document.documentElement.dataset.voidTheme = 'aurora';
  67  |     }, theme);
  68  |     for (const [label, width] of [['desktop', size.width], ['narrow', 390]] as const) {
  69  |       await page.setViewportSize({ width, height: size.height });
  70  |       await settled(page);
  71  |       if (target) {
  72  |         await target.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}-${label}.png` });
  73  |         continue;
  74  |       }
  75  |       const row = card(page).locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]');
  76  |       expect(await row.evaluate((el) => el.matches(':hover')), 'pointer off the row').toBe(false);
  77  |       await row.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}-${label}.png` });
  78  |     }
  79  |   }
  80  |   await page.setViewportSize(size);
  81  | }
  82  | 
  83  | test('pick one: one click answers, a double click sends once, stays locked after reload and in another window', async ({ page, browser }) => {
  84  |   const channel = await newChannel();
  85  |   await ask(channel, {
  86  |     question: 'Which release cadence do you want?',
  87  |     options: [{ label: 'Ship first' }, { label: 'Bundle with 0.23' }, { label: 'Wait a week' }],
  88  |     for: [user('answerer')],
  89  |     other: true,
  90  |   });
  91  |   const sent: string[] = [];
  92  |   page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  93  |   await open(page, channel, tokens().answerer);
  94  |   const other = await browser.newPage();
  95  |   await open(other, channel, tokens().answerer);
  96  |   await expect(option(page, 'A: Ship first')).toBeVisible();
  97  |   await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  98  |   await shot(page, 'open');
  99  | 
  100 |   await option(page, 'B: Bundle with 0.23').dblclick();
  101 |   await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  102 |   expect(sent).toHaveLength(1);
  103 |   await expect(card(page).getByRole('status')).toContainText(`Answered by @${user('answerer')}`);
  104 |   await expect(card(page).getByRole('status')).toContainText('B: Bundle with 0.23');
  105 |   await expect(card(page).getByRole('button')).toHaveCount(0);
  106 |   await shot(page, 'answered');
  107 | 
  108 |   await expect(card(other)).toHaveAttribute('data-question-state', 'answered');
  109 |   await page.reload();
  110 |   await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  111 |   await expect(card(page)).toContainText('B: Bundle with 0.23 (chosen)');
  112 |   await other.close();
  113 | });
  114 | 
  115 | test('people not in for see the card read-only, with who it is for', async ({ page }) => {
  116 |   const channel = await newChannel();
  117 |   await ask(channel, { question: 'Ready to ship?', options: [{ label: 'Yes' }, { label: 'No' }], for: [user('answerer')] });
  118 |   await open(page, channel, tokens().bystander);
  119 |   await expect(card(page)).toHaveAttribute('data-question-state', 'readonly');
  120 |   await expect(card(page)).toContainText(`For @${user('answerer')} to answer.`);
  121 |   await expect(card(page).getByRole('button')).toHaveCount(0);
  122 |   await shot(page, 'readonly');
  123 | });
  124 | 
  125 | test('several: checkboxes and Submit; other: its own send button', async ({ page }) => {
  126 |   const channel = await newChannel();
  127 |   await ask(channel, { question: 'Which platforms?', options: [{ label: 'Linux' }, { label: 'macOS' }, { label: 'Windows' }], multi: true, other: true, for: [user('answerer')] });
  128 |   await open(page, channel, tokens().answerer);
  129 |   await expect(card(page).getByRole('checkbox', { name: 'A: Linux' })).toBeVisible();
  130 |   await shot(page, 'multi');
  131 |   await card(page).getByRole('checkbox', { name: 'A: Linux' }).click();
  132 |   await card(page).getByRole('checkbox', { name: 'C: Windows' }).click();
```