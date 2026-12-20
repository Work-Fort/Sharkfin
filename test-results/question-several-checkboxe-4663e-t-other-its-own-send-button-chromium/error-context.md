# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: question.spec.ts >> several: checkboxes and Submit; other: its own send button
- Location: web/test/e2e/question.spec.ts:125:1

# Error details

```
Error: expect(locator).toBeVisible() failed

Locator: locator('.sf-question').last().getByRole('checkbox', { name: 'A: Linux' })
Expected: visible
Timeout: 5000ms
Error: element(s) not found

Call log:
  - Expect "toBeVisible" locator('.sf-question').last().getByRole('checkbox', { name: 'A: Linux' }) with timeout 5000ms
  - waiting for locator('.sf-question').last().getByRole('checkbox', { name: 'A: Linux' })

```

```yaml
- navigation:
  - link "Sharkfin":
    - /url: /
  - button "Mute notification sound" [pressed]: Sound
  - img "AN"
  - text: Answerer
  - button "Sign out"
- navigation "Sidebar navigation":
  - navigation "Sharkfin channels and direct messages":
    - searchbox "Search conversations"
    - button "Mark all as read"
    - button "Settings"
    - list:
      - listitem "Latest feed"
    - tablist:
      - tab "Channels" [selected]
      - tab "DMs"
    - tabpanel "Channels":
      - heading "Channels" [level=3]
      - list "Channels":
        - listitem "#ask-mxvmvp84-0":
          - text: "# ask-mxvmvp84-0"
          - status: "@1"
        - listitem "#ask-mxvmvsms-1": "# ask-mxvmvsms-1"
        - listitem "#general": "# general"
        - listitem "#lounge":
          - 'button "Collapse sub-channels for #lounge" [expanded]'
          - text: "# lounge"
        - listitem "#lounge-design": "# design"
        - listitem "#random": "# random"
        - listitem "#releases": "# releases"
- region "Sidebar width":
  - separator "Resize sidebar"
- main:
  - heading "Sharkfin" [level=1]
  - text: "# ask-mxvmvsms-1"
  - 'button "Star #ask-mxvmvsms-1"'
  - combobox "Channel notifications":
    - option "All messages" [selected]
    - option "Mentions only"
    - option "Muted"
  - separator
  - text: Beginning of conversation
  - separator: New
  - img "asker-chromium": AC
  - text: asker-chromium agent
  - time: 9:18 AM
  - paragraph: "@answerer-chromium Which platforms?"
  - list:
    - listitem: "A: Linux"
    - listitem: "B: macOS"
    - listitem: "C: Windows"
    - listitem: "Other: free text answer (several choices allowed)"
  - toolbar "Message actions":
    - button "Add reaction"
    - button "Copy message text": Copy
    - button "Reply options": Reply
  - 'textbox "Message #ask-mxvmvsms-1"'
  - button "Attach files"
  - button "Toggle formatting toolbar": Aa
  - button "Send message" [disabled]: Send
```

# Test source

```ts
  29  |   const { daemonAddr } = getConfig();
  30  |   await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  31  |   await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  32  |   await expect(page.locator('void-compose-input')).toBeVisible();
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
> 129 |   await expect(card(page).getByRole('checkbox', { name: 'A: Linux' })).toBeVisible();
      |                                                                        ^ Error: expect(locator).toBeVisible() failed
  130 |   await shot(page, 'multi');
  131 |   await card(page).getByRole('checkbox', { name: 'A: Linux' }).click();
  132 |   await card(page).getByRole('checkbox', { name: 'C: Windows' }).click();
  133 |   await card(page).getByRole('button', { name: 'Submit' }).click();
  134 |   await expect(card(page).getByRole('status')).toContainText('A: Linux, C: Windows');
  135 | 
  136 |   await ask(channel, { question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] });
  137 |   await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  138 |   await card(page).getByRole('textbox', { name: 'Other' }).fill('Next week');
  139 |   await card(page).getByRole('button', { name: 'Send' }).click();
  140 |   await expect(card(page).getByRole('status')).toContainText('Other: Next week');
  141 | });
  142 | 
  143 | test('other: Enter in the field sends it; blank Enter asks for an answer; Shift+Enter does not send', async ({ page }) => {
  144 |   const channel = await newChannel();
  145 |   const sent: string[] = [];
  146 |   page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  147 |   await ask(channel, { question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] });
  148 |   await open(page, channel, tokens().answerer);
  149 |   await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  150 |   const field = card(page).getByRole('textbox', { name: 'Other' });
  151 | 
  152 |   // Blank: the card asks for an answer and stays open.
  153 |   await field.fill('   ');
  154 |   await field.press('Enter');
  155 |   await expect(card(page).getByRole('alert')).toHaveText('Write an answer first.');
  156 |   await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  157 | 
  158 |   // Shift+Enter: no answer.
  159 |   await field.fill('Next week');
  160 |   await field.press('Shift+Enter');
  161 |   await page.waitForTimeout(300);
  162 |   await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  163 |   expect(sent).toHaveLength(0);
  164 |   await shot(page, 'other-typed');
  165 | 
  166 |   // Enter: typed (not filled), so the field's live value is what is sent.
  167 |   await field.fill('');
  168 |   await field.pressSequentially('Next week');
  169 |   await field.press('Enter');
  170 |   await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  171 |   expect(sent).toHaveLength(1);
  172 |   await expect(card(page).getByRole('status')).toContainText('Other: Next week');
  173 |   await expect(card(page).getByRole('textbox', { name: 'Other' })).toHaveCount(0);
  174 |   // The reply is posted to the channel.
  175 |   await expect(page.locator('.sf-msg').filter({ hasNotText: 'Anything else?' }).last()).toContainText('Next week');
  176 |   await shot(page, 'other-entered');
  177 | });
  178 | 
  179 | test('pictures: each option shows its image; opening it never chooses', async ({ page }) => {
  180 |   // The links the page presses to save a file, as Scope sees them.
  181 |   await page.addInitScript(() => {
  182 |     const saves: Array<{ download: string | null; target: string | null }> = [];
  183 |     Object.assign(window, { sfSaves: saves });
  184 |     document.addEventListener(
  185 |       'click',
  186 |       (e) => {
  187 |         const a = (e.composedPath()[0] as Element | undefined)?.closest?.('a[download]') as HTMLAnchorElement | null;
  188 |         if (a?.hidden) saves.push({ download: a.getAttribute('download'), target: a.getAttribute('target') });
  189 |       },
  190 |       true,
  191 |     );
  192 |   });
  193 |   const channel = await newChannel();
  194 |   await page.goto('about:blank');
  195 |   const { daemonAddr } = getConfig();
  196 |   const ids: string[] = [];
  197 |   const bytes: Record<string, Buffer> = {};
  198 |   const colours = { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] } as const;
  199 |   for (const [i, name] of (['red.png', 'blue.png'] as const).entries()) {
  200 |     const f = await png(page, name, 640 + i * 10, 400, `rgb(${colours[name].join(',')})`);
  201 |     bytes[name] = f.buffer;
  202 |     const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${name}`, {
  203 |       method: 'POST',
  204 |       headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'image/png' },
  205 |       body: new Uint8Array(f.buffer),
  206 |     });
  207 |     expect(res.ok).toBe(true);
  208 |     ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  209 |   }
  210 |   await ask(channel, {
  211 |     question: 'Which cover?',
  212 |     options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
  213 |     attachment_ids: ids,
  214 |     for: [user('answerer')],
  215 |   });
  216 |   await open(page, channel, tokens().answerer);
  217 |   const pics = card(page).locator('.sf-question__picture img');
  218 |   await expect(pics).toHaveCount(2);
  219 |   await expect.poll(async () => (await pics.first().boundingBox())?.width ?? 0).toBeGreaterThan(100);
  220 |   // Each option shows its own picture: its file, in its colour, above its button.
  221 |   for (const [i, [label, file]] of ([['A: Red', 'red.png'], ['B: Blue', 'blue.png']] as const).entries()) {
  222 |     const rgb = colours[file];
  223 |     const picture = card(page).locator('void-image').filter({ hasText: label });
  224 |     await expect(picture.locator('img')).toHaveAttribute('alt', file);
  225 |     await expect(card(page).locator('void-image').nth(i).locator('img')).toHaveAttribute('alt', file);
  226 |     await imageLoaded(picture.locator('img'));
  227 |     const got = await centreColour(page, picture.locator('img'));
  228 |     for (const [c, want] of rgb.entries()) expect(Math.abs(got[c]! - want), `${label}: ${got}`).toBeLessThan(24);
  229 |     const [pic, button] = [await picture.boundingBox(), await option(page, label).boundingBox()];
```