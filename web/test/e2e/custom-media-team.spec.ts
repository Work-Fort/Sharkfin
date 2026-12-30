// Custom emojis and stickers of one team, against the real daemon: uploaded and managed by its members, found in the
// pickers under the team's name, and hidden from everyone else in the same channel.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { fixture, request } from './files';
import { getConfig, openScopeHost } from './scope-host';

const TEAM = { id: 'tm-design', name: 'Design Guild' };
const browser = () => test.info().project.name;
const tokens = () => getConfig().teamMediaTokens[browser()]!;
const manager = () => getConfig().superAdminToken;
/** Names are unique in the team, which both browsers' runs share. */
const run = Date.now().toString(36);
const named = (name: string) => `${name}-${browser().slice(0, 2)}${run}`;

interface Asset { id: string; name: string }
async function upload(token: string, name: string, opts: { file?: string; kind?: string; team?: boolean; altText?: string } = {}): Promise<Asset> {
  const { file = 'emoji-star.webp', kind = 'EMOJI', team = true, altText = `The ${name}` } = opts;
  const form = new FormData();
  form.append('scope', team ? 'CUSTOM_MEDIA_SCOPE_TEAM' : 'CUSTOM_MEDIA_SCOPE_FORT');
  if (team) form.append('team_id', TEAM.id);
  form.append('kind', `CUSTOM_MEDIA_KIND_${kind}`);
  form.append('name', named(name));
  form.append('alt_text', altText);
  form.append('file', new Blob([new Uint8Array(fixture(file))], { type: 'image/webp' }), file);
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/custom-media`, { method: 'POST', headers: { Authorization: `Bearer ${token}` }, body: form });
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  return res.json();
}

let channel = '';
test.beforeAll(async () => {
  channel = `team-emoji-${browser()}-${run}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const token of [...Object.values(tokens()), manager()]) await request('channel_join', { channel }, token);
});
test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

async function open(page: Page, token: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input textarea')).toBeVisible();
}
async function openPicker(page: Page): Promise<Locator> {
  const toggle = page.getByRole('button', { name: 'Toggle formatting toolbar' });
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
  await page.locator('.sf-format-emoji').getByRole('button', { name: 'Emoji', exact: true }).click();
  const picker = page.locator('.sf-compose-picker');
  await expect(picker).toBeVisible();
  return picker;
}
async function openSettings(page: Page): Promise<Locator> {
  const settings = page.getByRole('button', { name: 'Settings', exact: true }).filter({ visible: true });
  const menu = page.getByRole('button', { name: 'Toggle conversations' });
  if (await menu.isVisible()) await menu.click(); // On a phone the sidebar is in a drawer.
  // The drawer of the Scope test host has no button: slide it in, and out again.
  const drawer = page.locator('#sidebar');
  const slide = (transform: string) => drawer.evaluateAll((els, t) => els.forEach((el) => (el as HTMLElement).style.setProperty('transform', t)), transform);
  await slide('none');
  await settings.click();
  await slide('');
  await page.locator('void-tabs-trigger[value="emojis"]').click();
  const panel = page.locator('void-tabs-content[value="emojis"]');
  await expect(panel.locator('.sf-custom-upload')).toBeVisible();
  return panel;
}
const select = (panel: Locator, label: string) => panel.getByRole('combobox', { name: label, exact: true });
const search = (picker: Locator) => picker.locator('input[type="search"]');
const expectLoaded = (img: Locator) =>
  expect.poll(() => img.evaluate((el) => (el as HTMLImageElement).complete && (el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
const sendEmoji = (text: string, asset: Asset, token: string) => {
  const body = `${text} :${asset.name}:`;
  return request('send_message', { channel, body, custom_emoji_spans: [{ start: text.length + 1, end: body.length, asset_id: asset.id }] }, token);
};

test('a member uploads for the team, and changes only their own', async ({ page }) => {
  const mates = await upload(tokens().mate, 'mates');
  await open(page, tokens().member);
  const panel = await openSettings(page);
  await expect(panel.locator('[aria-label="Emoji settings"]')).toHaveCount(0);
  await expect(panel.locator('void-segmented-control[aria-label="Scope"]')).toHaveCount(0);
  await expect(panel.getByText('Only members of this team can see or use it.')).toBeVisible();

  const name = named('ours');
  await panel.locator('input[type="file"]').setInputFiles({ name: 'star.webp', mimeType: 'image/webp', buffer: fixture('emoji-star.webp') });
  await panel.locator('void-input[name="custom_media_name"] input').fill(name);
  await panel.locator('void-input[name="custom_media_alt"] input').fill('Our star');
  await panel.getByRole('button', { name: 'Upload emoji' }).click();
  await expect(panel.getByText('Choose a team first.')).toBeVisible();
  await select(panel, 'Team').selectOption({ label: TEAM.name });
  await panel.getByRole('button', { name: 'Upload emoji' }).click();
  await expect(panel.getByText(`Uploaded :${name}:.`)).toBeVisible();

  await panel.locator('void-input[name="custom_media_search"] input').fill(run);
  const row = (n: string) => panel.locator('.sf-custom-media__row', { hasText: `:${n}:` });
  await expect(row(name).locator('.sf-custom-media__owner')).toHaveText(TEAM.name);
  await expect(row(mates.name)).toBeVisible();
  await expect(panel.getByRole('button', { name: `Edit ${mates.name}` })).toHaveCount(0);
  const renamed = named('ours-2');
  await panel.getByRole('button', { name: `Edit ${name}` }).click();
  await panel.locator('void-input[name="edit_name"] input').fill(renamed);
  await panel.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(row(renamed)).toBeVisible();
  await panel.getByRole('button', { name: `Retire ${renamed}` }).click();
  await page.locator('.sf-custom-retire').getByRole('button', { name: 'Retire for good' }).click();
  await expect(row(renamed)).toHaveCount(0);
});

test('who manages the emojis uploads for either, and filters by scope', async ({ page }) => {
  const fort = await upload(manager(), 'twin', { team: false });
  const team = await upload(tokens().mate, 'twin');
  await open(page, manager());
  const panel = await openSettings(page);
  await expect(select(panel, 'Team')).toHaveCount(0);
  await panel.locator('void-segmented-control[aria-label="Scope"]').getByText('Team', { exact: true }).click();
  await expect(select(panel, 'Team')).toBeVisible();

  await panel.locator('void-input[name="custom_media_search"] input').fill(fort.name);
  const rows = panel.locator('.sf-custom-media__row');
  await expect(rows).toHaveCount(2);
  const filter = select(panel, 'Scope');
  await filter.selectOption({ label: TEAM.name });
  await expect(rows).toHaveCount(1);
  await expect(rows).toHaveAttribute('data-asset', team.id);
  await filter.selectOption({ label: 'Fort' });
  await expect(rows).toHaveAttribute('data-asset', fort.id);
  await expect(rows.locator('.sf-custom-media__owner')).toHaveText('Fort');
});

test('the picker tells two of the same name apart, and sends the one picked', async ({ page }) => {
  const fort = await upload(manager(), 'same', { team: false });
  const team = await upload(tokens().mate, 'same');
  await open(page, tokens().member);
  const picker = (await openPicker(page)).locator('void-emoji-picker');
  await search(picker).fill(team.name);
  await expect(picker.locator(`[aria-label="${fort.name} (Fort)"]`)).toHaveCount(1);
  await picker.locator(`[aria-label="${team.name} (${TEAM.name})"]`).click();
  await expect(page.locator('void-compose-input textarea')).toHaveValue(new RegExp(`:${team.name}:`));
  await page.keyboard.press('Enter');
  const img = page.locator('.sf-msg').last().locator('.sf-msg__text img');
  await expectLoaded(img);
  await expect(img).toHaveAttribute('src', new RegExp(team.id));

  // A tab of the team's own, headed with its name.
  const again = (await openPicker(page)).locator('void-emoji-picker');
  await expect(again.getByRole('tab', { name: TEAM.name })).toHaveCount(1);
});

test('others in the channel get placeholders, also live', async ({ page, browser: b }) => {
  const star = await upload(tokens().member, 'secret');
  const rocket = await upload(tokens().member, 'secret-stick', { kind: 'STICKER', file: 'sticker-rocket.webp' });
  const other = await b.newPage();
  await open(page, tokens().mate);
  await open(other, tokens().outsider);
  const { id } = await sendEmoji('For the team', star, tokens().member);
  await request('reaction_add', { message_id: id, custom_emoji_id: star.id }, tokens().member);
  await request('send_message', { channel, body: `:${rocket.name}:`, sticker_id: rocket.id }, tokens().member);

  await expectLoaded(page.locator('.sf-msg', { hasText: 'For the team' }).locator('.sf-msg__text img'));
  await expectLoaded(page.locator('.sf-custom-sticker img').last());
  for (const reload of [false, true]) {
    if (reload) await other.reload();
    const row = other.locator('.sf-msg', { hasText: 'For the team' });
    await expect(row.locator('.sf-msg__text').getByRole('img', { name: "Custom emoji you can't see" })).toBeVisible();
    await expect(row.locator('void-reaction .sf-custom-emoji--hidden')).toHaveCount(1);
    await expect(other.locator('.sf-custom-sticker--hidden').last()).toHaveAttribute('aria-label', "Custom sticker you can't see");
    const html = await other.content();
    for (const secret of [star.id, star.name, rocket.id, rocket.name, TEAM.name]) expect(html).not.toContain(secret);
  }
  await other.close();
});

const SHOTS = process.env.CUSTOM_MEDIA_SHOTS_DIR;
for (const host of ['standalone', 'scope'] as const) {
  for (const [size, viewport] of [['desktop', { width: 1200, height: 900 }], ['phone', { width: 390, height: 844 }]] as const) {
    test(`pictures of a team set, dark and light: ${host}, ${size}`, async ({ page }) => {
      test.skip(!SHOTS, 'only when CUSTOM_MEDIA_SHOTS_DIR is set');
      test.setTimeout(90_000);
      const team = await upload(tokens().mate, `gold-star-${host[0]}${size[0]}`, { altText: 'A gold star' });
      await upload(manager(), `gold-star-${host[0]}${size[0]}`, { team: false, altText: 'A gold star' });
      const rocket = await upload(tokens().mate, `liftoff-${host[0]}${size[0]}`, { kind: 'STICKER', file: 'sticker-rocket.webp', altText: 'A rocket' });
      await sendEmoji('The new logo is ready', team, tokens().mate);
      await request('send_message', { channel, body: `:${rocket.name}:`, sticker_id: rocket.id }, tokens().mate);
      for (const theme of ['dark', 'light'] as const) {
        const shot = async (name: string) => {
          await page.waitForTimeout(350); // Transitions.
          await page.screenshot({ path: `${SHOTS}/${host}-${size}-${theme}-${name}.png` });
        };
        const go = async (token: string) => {
          await page.context().clearCookies();
          await page.unrouteAll({ behavior: 'ignoreErrors' });
          if (host === 'scope') await openScopeHost(page, { token, channel });
          else await open(page, token);
          await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
          await expect(page.locator('.sf-msg', { hasText: 'The new logo is ready' })).toBeVisible();
        };
        await page.setViewportSize(viewport);
        await page.emulateMedia({ colorScheme: theme });
        await go(tokens().outsider);
        await expect(page.locator('.sf-custom-sticker--hidden').last()).toBeVisible();
        await shot('message-outsider');
        await go(manager());
        await expectLoaded(page.locator('.sf-custom-sticker img').last());
        await shot('message-member');
        const picker = (await openPicker(page)).locator('void-emoji-picker');
        // It grows and moves once its emojis have loaded, which selects All.
        await expect(picker.getByRole('tab', { name: 'All', exact: true })).toHaveAttribute('aria-selected', 'true');
        await page.waitForTimeout(350);
        await picker.getByRole('tab', { name: TEAM.name }).click();
        await expect(picker.getByRole('tab', { name: TEAM.name })).toHaveAttribute('aria-selected', 'true');
        await shot('picker-team');
        await page.keyboard.press('Escape');
        const panel = await openSettings(page);
        await panel.locator('void-segmented-control[aria-label="Scope"]').getByText('Team', { exact: true }).click();
        await shot('settings-upload');
        await panel.locator('void-input[name="custom_media_search"] input').fill(run);
        await panel.locator('.sf-custom-media__row').first().scrollIntoViewIfNeeded();
        await shot('settings-library');
      }
    });
  }
}
