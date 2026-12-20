// Cards agents send with `a2ui` (sharkfin send --a2ui), against a real daemon: one card per basic component, two
// messages sharing a surfaceId, the strict surface, and what the server refuses.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request, fixture, png, imageLoaded } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const CATALOG = 'https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json';

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `card-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const card = (components: object[], surfaceId = 'main') => [{ version: '1.0', createSurface: { surfaceId, catalogId: CATALOG, components } }];
const send = (channel: string, body: string, a2ui: object) => request('send_message', { channel, body, a2ui }, tokens().asker);

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

// One card per displayable basic component (Buttons are in agent-card-actions.spec.ts).
const perComponent: Record<string, { components: object[]; shows: string }> = {
  Text: { components: [{ id: 'root', component: 'Text', text: 'Text component **bold**' }], shows: 'Text component' },
  Icon: { components: [{ id: 'root', component: 'Column', children: ['i', 't'] }, { id: 'i', component: 'Icon', name: 'home' }, { id: 't', component: 'Text', text: 'Icon card' }], shows: 'Icon card' },
  Row: { components: [{ id: 'root', component: 'Row', children: ['t'] }, { id: 't', component: 'Text', text: 'Row card' }], shows: 'Row card' },
  Column: { components: [{ id: 'root', component: 'Column', children: ['t'] }, { id: 't', component: 'Text', text: 'Column card' }], shows: 'Column card' },
  List: { components: [{ id: 'root', component: 'List', children: ['t'] }, { id: 't', component: 'Text', text: 'List card' }], shows: 'List card' },
  Card: { components: [{ id: 'root', component: 'Card', child: 't' }, { id: 't', component: 'Text', text: 'Card card' }], shows: 'Card card' },
  Tabs: { components: [{ id: 'root', component: 'Tabs', tabs: [{ title: 'One', child: 't' }] }, { id: 't', component: 'Text', text: 'Tabs card' }], shows: 'One' },
  Modal: { components: [{ id: 'root', component: 'Modal', trigger: 't', content: 'c' }, { id: 't', component: 'Text', text: 'Modal trigger' }, { id: 'c', component: 'Text', text: 'Modal body' }], shows: 'Modal trigger' },
  Divider: { components: [{ id: 'root', component: 'Column', children: ['t', 'd'] }, { id: 't', component: 'Text', text: 'Divider card' }, { id: 'd', component: 'Divider' }], shows: 'Divider card' },
  TextField: { components: [{ id: 'root', component: 'TextField', label: 'Your name', value: '' }], shows: 'Your name' },
  CheckBox: { components: [{ id: 'root', component: 'CheckBox', label: 'Tick me', value: false }], shows: 'Tick me' },
  ChoicePicker: { components: [{ id: 'root', component: 'ChoicePicker', label: 'Pick one', options: [{ label: 'Alpha', value: 'a' }], value: [] }], shows: 'Pick one' },
  Slider: { components: [{ id: 'root', component: 'Slider', label: 'Volume', min: 0, max: 10, value: 3 }], shows: 'Volume' },
  DateTimeInput: { components: [{ id: 'root', component: 'DateTimeInput', label: 'When', value: '2026-12-20' }], shows: 'When' },
};

for (const [name, c] of Object.entries(perComponent)) {
  test(`a ${name} card is drawn by the strict surface`, async ({ page }) => {
    const channel = await newChannel();
    await send(channel, `plain text of the ${name} card`, card(c.components));
    await open(page, channel);
    const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
    await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
    await expect(msg.locator('void-a2ui-surface')).toContainText(c.shows);
    await expect(msg.locator('void-a2ui-surface')).toHaveJSProperty('strict', true);
  });
}

test('two messages with the same surfaceId do not affect each other; screenshots', async ({ page }) => {
  const channel = await newChannel();
  await send(channel, 'first plain', card([{ id: 'root', component: 'Text', text: 'FIRST card' }]));
  await send(channel, 'second plain', card([{ id: 'root', component: 'Text', text: 'SECOND card' }]));
  await open(page, channel);
  const surfaces = page.locator('void-a2ui-surface');
  await expect(surfaces).toHaveCount(2);
  await expect(surfaces.nth(0)).toContainText('FIRST card');
  await expect(surfaces.nth(0)).not.toContainText('SECOND card');
  await expect(surfaces.nth(1)).toContainText('SECOND card');
  if (SHOTS) {
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.waitForTimeout(250);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-cards-${theme}.png` });
    }
  }
});

test('a card the server refuses is not posted, and says why', async () => {
  const channel = await newChannel();
  const refusals: [string, string, object][] = [
    ['no plain text', '', card([{ id: 'root', component: 'Text', text: 'x' }])],
    ['v0.9', 'x', [{ version: 'v0.9', createSurface: { surfaceId: 'main', catalogId: CATALOG, components: [] } }]],
    ['other function', 'x', card([{ id: 'root', component: 'Button', child: 't', action: { functionCall: { '@call': 'formatString', args: { value: 'x' } } } }, { id: 't', component: 'Text', text: 'x' }])],
    ['openUrl inside text', 'x', card([{ id: 'root', component: 'Text', text: { '@call': 'formatString', args: { value: "Hi ${openUrl(url: 'https://example.com')}" } } }])],
    ['remote image', 'x', card([{ id: 'root', component: 'Image', url: 'https://example.com/a.png' }])],
    ['unknown attachment', 'x', card([{ id: 'root', component: 'Image', url: 'attachment:nope.png' }])],
    ['password field', 'x', card([{ id: 'root', component: 'TextField', label: 'Pw', variant: 'obscured', value: '' }])],
    ['other catalog', 'x', [{ version: '1.0', createSurface: { surfaceId: 'main', catalogId: 'https://example.com/c.json', components: [{ id: 'root', component: 'Text', text: 'x' }] } }]],
    ['two messages', 'x', [...card([{ id: 'root', component: 'Text', text: 'x' }]), ...card([{ id: 'root', component: 'Text', text: 'y' }], 'other')]],
  ];
  for (const [name, body, a2ui] of refusals) {
    await expect(send(channel, body, a2ui), name).rejects.toThrow();
  }
});

// Media: real uploads, named `attachment:<filename>`, drawn inside the card and not listed again below it.
async function upload(channel: string, name: string, mimeType: string, buffer: Buffer, size?: [number, number]): Promise<string> {
  const { daemonAddr } = getConfig();
  const dims = size ? `&width=${size[0]}&height=${size[1]}` : '';
  const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(name)}${dims}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': mimeType },
    body: new Uint8Array(buffer),
  });
  expect(res.ok, `upload ${name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}
const sendWith = (channel: string, body: string, a2ui: object, ids: string[]) =>
  request('send_message', { channel, body, a2ui, attachment_ids: ids }, tokens().asker);

async function expectOnlyInCard(msg: ReturnType<Page['locator']>, mediaSelector: string) {
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await expect(msg.locator(`.sf-agent-card ${mediaSelector}`)).toHaveCount(1);
  // not a second time below the card
  await expect(msg.locator(mediaSelector)).toHaveCount(1);
}

test('an Image card shows the attached picture once', async ({ page }) => {
  const channel = await newChannel();
  await open(page, channel);
  const pic = await png(page, 'card-pic.png', 64, 48);
  const id = await upload(channel, pic.name, pic.mimeType, pic.buffer, [64, 48]);
  await sendWith(channel, 'a picture card', card([{ id: 'root', component: 'Image', url: 'attachment:card-pic.png', description: 'A blue box' }]), [id]);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expectOnlyInCard(msg, 'img');
  await imageLoaded(msg.locator('.sf-agent-card img').first());
});

test('a Video card plays the attached video once', async ({ page }) => {
  const channel = await newChannel();
  const id = await upload(channel, 'card-clip.webm', 'video/webm', fixture('clip.webm'), [160, 90]);
  await sendWith(channel, 'a video card', card([{ id: 'root', component: 'Video', url: 'attachment:card-clip.webm' }]), [id]);
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expectOnlyInCard(msg, 'video');
  await expect.poll(() => msg.locator('video').first().evaluate((v: HTMLVideoElement) => v.readyState)).toBeGreaterThanOrEqual(1);
});

test('an AudioPlayer card plays the attached audio once', async ({ page }) => {
  const channel = await newChannel();
  const id = await upload(channel, 'card-tone.mp3', 'audio/mpeg', fixture('tone.mp3'));
  await sendWith(channel, 'an audio card', card([{ id: 'root', component: 'AudioPlayer', url: 'attachment:card-tone.mp3' }]), [id]);
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expectOnlyInCard(msg, 'audio');
  await expect.poll(() => msg.locator('audio').first().evaluate((a: HTMLAudioElement) => a.readyState)).toBeGreaterThanOrEqual(1);
});

test('a card with long text and media fits the message; screenshots', async ({ page }) => {
  test.skip(!SHOTS, 'screenshots only when AGENT_CARD_SHOTS_DIR is set');
  const channel = await newChannel();
  await open(page, channel);
  const pic = await png(page, 'wide.png', 600, 400);
  const ids = [
    await upload(channel, pic.name, pic.mimeType, pic.buffer, [600, 400]),
    await upload(channel, 'look.webm', 'video/webm', fixture('clip.webm'), [160, 90]),
    await upload(channel, 'look.mp3', 'audio/mpeg', fixture('tone.mp3')),
  ];
  const long = 'A_very_long_unbroken_word_that_must_wrap_' + 'x'.repeat(120) + ' and then many ordinary words '.repeat(8);
  await sendWith(channel, 'media card', card([
    { id: 'root', component: 'Card', child: 'col' },
    { id: 'col', component: 'Column', children: ['h', 't', 'i', 'v', 'a'] },
    { id: 'h', component: 'Text', text: '# Report', variant: 'body' },
    { id: 't', component: 'Text', text: long },
    { id: 'i', component: 'Image', url: 'attachment:wide.png' },
    { id: 'v', component: 'Video', url: 'attachment:look.webm' },
    { id: 'a', component: 'AudioPlayer', url: 'attachment:look.mp3' },
  ]), ids);
  await page.reload();
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  mkdirSync(SHOTS!, { recursive: true });
  for (const [size, vp] of [['desktop', { width: 1280, height: 900 }], ['phone', { width: 390, height: 844 }]] as const) {
    await page.setViewportSize(vp);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
      await page.waitForTimeout(300);
      await msg.scrollIntoViewIfNeeded();
      const box = await msg.boundingBox();
      const card = await msg.locator('.sf-agent-card').boundingBox();
      expect(card!.x + card!.width, `${size} ${theme}: card fits the message`).toBeLessThanOrEqual(box!.x + box!.width + 1);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-media-${size}-${theme}.png` });
      await msg.locator('.sf-agent-card__audio').scrollIntoViewIfNeeded();
      await page.waitForTimeout(200);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-audio-${size}-${theme}.png` });
    }
  }
});

// openUrl: the address is shown first and opens only after the person agrees.
const linkCard = (url: string | object, dataModel?: object) => [{
  version: '1.0',
  createSurface: {
    surfaceId: 'main',
    catalogId: CATALOG,
    ...(dataModel ? { dataModel } : {}),
    components: [
      { id: 'root', component: 'Button', child: 't', action: { functionCall: { '@call': 'openUrl', args: { url } } } },
      { id: 't', component: 'Text', text: 'Read more' },
    ],
  },
}];

// window.open is replaced so a test can see what the card tried to open, and nothing really opens.
async function trackPopups(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const w = window as unknown as { __opened: string[] };
    w.__opened = [];
    window.open = (u?: string | URL) => {
      w.__opened.push(String(u));
      return null;
    };
  });
}
const opens = (page: Page) => page.evaluate(() => (window as unknown as { __opened: string[] }).__opened);

test('an openUrl button shows the address, cancel opens nothing, agree opens it once', async ({ page }) => {
  const channel = await newChannel();
  await trackPopups(page);
  await send(channel, 'link card', linkCard('https://example.com/read?x=1'));
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await msg.locator('void-a2ui-surface').getByText('Read more').click();
  await expect(msg.getByTestId('agent-card-open-url')).toHaveText('https://example.com/read?x=1');
  expect(await opens(page)).toEqual([]);
  await msg.locator('[data-action="cancel-open"]').click();
  await expect(msg.getByTestId('agent-card-open-url')).toHaveCount(0);
  expect(await opens(page)).toEqual([]);
  await msg.locator('void-a2ui-surface').getByText('Read more').click();
  await msg.locator('[data-action="confirm-open"]').click();
  await expect.poll(() => opens(page)).toEqual(['https://example.com/read?x=1']);
});

test('the link prompt takes the focus on Cancel, Escape cancels, and the focus goes back to the button', async ({ page }) => {
  const channel = await newChannel();
  await trackPopups(page);
  await send(channel, 'link card', linkCard('https://example.com/read'));
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  const deepActive = () => page.evaluate(() => {
    let a: Element | null = document.activeElement;
    while (a?.shadowRoot?.activeElement) a = a.shadowRoot.activeElement;
    const host = a?.getRootNode() instanceof ShadowRoot ? ((a.getRootNode() as ShadowRoot).host as HTMLElement) : (a as HTMLElement | null);
    return { tag: host?.tagName.toLowerCase() ?? '', action: host?.getAttribute('data-action') ?? '', text: host?.textContent?.trim() ?? '' };
  });
  const trigger = msg.locator('void-a2ui-surface').getByRole('button', { name: 'Read more' });
  await trigger.focus();
  await page.keyboard.press('Enter');
  await expect(msg.getByTestId('agent-card-open-url')).toBeVisible();
  await expect.poll(deepActive).toMatchObject({ action: 'cancel-open' });
  await page.keyboard.press('Escape');
  await expect(msg.getByTestId('agent-card-open-url')).toHaveCount(0);
  await expect.poll(async () => (await deepActive()).text).toContain('Read more');
  expect(await opens(page)).toEqual([]);
});

test('link prompt screenshots', async ({ page }) => {
  test.setTimeout(90_000);
  test.skip(!SHOTS, 'screenshots only when AGENT_CARD_SHOTS_DIR is set');
  const channel = await newChannel();
  await trackPopups(page);
  const long = `https://example.com/${'a-very-long-path-segment/'.repeat(8)}file.html?utm_source=${'x'.repeat(120)}`;
  await send(channel, 'short link', linkCard('https://example.com/read'));
  await send(channel, 'long link', linkCard(long));
  await open(page, channel);
  const msgs = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') });
  await expect(msgs).toHaveCount(2);
  mkdirSync(SHOTS!, { recursive: true });
  for (const [name, index] of [['short', 0], ['long', 1]] as const) {
    const msg = msgs.nth(index);
    await page.setViewportSize({ width: 1280, height: 800 });
    await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
    await msg.locator('void-a2ui-surface').getByRole('button', { name: 'Read more' }).click({ timeout: 10_000 });
    await expect(msg.getByTestId('agent-card-open-url')).toBeVisible();
    for (const [vp, size] of [['desktop', { width: 1280, height: 800 }], ['phone', { width: 390, height: 780 }]] as const) {
      await page.setViewportSize(size);
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => {
          document.documentElement.dataset.theme = t;
          document.documentElement.dataset.voidTheme = 'aurora';
        }, theme);
        await msg.scrollIntoViewIfNeeded();
        await page.mouse.move(0, 0);
        await page.waitForTimeout(400);
        await page.screenshot({ timeout: 10_000, path: `${SHOTS}/${test.info().project.name}-link-prompt-${name}-${vp}-${theme}.png` });
      }
    }
    await page.setViewportSize({ width: 1280, height: 800 });
    await msg.locator('[data-action="cancel-open"]').click({ timeout: 10_000 });
  }
});

test('a javascript: address from the data model never opens', async ({ page }) => {
  const channel = await newChannel();
  await trackPopups(page);
  await send(channel, 'bound link', linkCard({ '@path': '/u' }, { u: 'javascript:alert(1)' }));
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await msg.locator('void-a2ui-surface').getByText('Read more').click();
  await page.waitForTimeout(300);
  await expect(msg.getByTestId('agent-card-open-url')).toHaveCount(0);
  expect(await opens(page)).toEqual([]);
});

test('a javascript: address in the card itself is refused by the server', async () => {
  const channel = await newChannel();
  await expect(send(channel, 'x', linkCard('javascript:alert(1)'))).rejects.toThrow();
});

test('a card built over several messages is drawn as one surface', async ({ page }) => {
  const channel = await newChannel();
  await send(channel, 'built card', [
    { version: '1.0', createSurface: { surfaceId: 'main', catalogId: CATALOG } },
    { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'root', component: 'Text', text: { '@path': '/greeting' } }] } },
    { version: '1.0', updateDataModel: { surfaceId: 'main', value: { greeting: 'Built in three messages' } } },
  ]);
  await open(page, channel);
  const msg = page.locator('.sf-msg').filter({ has: page.locator('void-a2ui-surface') }).last();
  await expect(msg.locator('.sf-agent-card')).toHaveAttribute('data-agent-card-state', 'ready');
  await expect(msg.locator('void-a2ui-surface')).toContainText('Built in three messages');
});

test('an incomplete several-message card is refused', async () => {
  const channel = await newChannel();
  await expect(send(channel, 'x', [
    { version: '1.0', createSurface: { surfaceId: 'main', catalogId: CATALOG } },
    { version: '1.0', updateComponents: { surfaceId: 'main', components: [{ id: 'root', component: 'Card', child: 'later' }] } },
  ])).rejects.toThrow();
});
