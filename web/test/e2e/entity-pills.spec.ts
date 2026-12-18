// Work item and Hive doc IDs resolve to clickable pills through Scope's entity bridge (#workfort#1224).
import { test, expect, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';
import WebSocket from 'ws';
import { installColorHelpers } from './color';

interface Config {
  daemonAddr: string;
  adminToken: string;
}

function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

const CHANNEL = `ent-${Date.now().toString(36)}`;
const WI = 'wi_04063536';
const WI12 = 'wi_0123456789ab';
const DOC = 'doc_5022e24a7566f03c';
const MISSING = 'wi_deadbeef';
const BODY =
  `@admin shipped ${WI} for #${CHANNEL}, see \`${DOC}\` and ${WI12}. ` +
  `Still raw: ${MISSING} and \`${MISSING}\`; untouched: \`flow items get ${WI}\` and [${WI}](https://example.com/x).`;
const FENCED = '```\n' + WI + '\n```';

const ENTITIES = {
  [WI]: {
    id: WI,
    kind: 'work_item',
    title: 'feat(web): clickable entity pills',
    route: `/forts/home/flow/work-items/${WI}?project_id=prj_1`,
    status: 'In progress',
    subtitle: 'sharkfin-sdlc',
  },
  [WI12]: {
    id: WI12,
    kind: 'work_item',
    title: 'A very long work item title that has to be cut off on one line',
    route: `/forts/home/flow/work-items/${WI12}`,
    status: 'Review',
    tone: 'warning',
  },
  [DOC]: {
    id: DOC,
    kind: 'memory_doc',
    title: 'Naming convention',
    route: `/forts/home/hive/docs/${DOC}`,
    subtitle: 'team',
    tone: 'success',
  },
};

test.beforeAll(async () => {
  const { daemonAddr, adminToken } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${adminToken}` } });
  await new Promise<void>((resolve, reject) => {
    ws.once('open', () => resolve());
    ws.once('error', reject);
  });
  let ref = 0;
  const request = (type: string, d: object) =>
    new Promise<void>((resolve, reject) => {
      const id = `ent-${++ref}`;
      const onMessage = (raw: unknown) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== id) return;
        ws.off('message', onMessage);
        if (msg.ok) resolve();
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      };
      ws.on('message', onMessage);
      ws.send(JSON.stringify({ type, d, ref: id }));
    });
  await request('channel_create', { name: CHANNEL, public: true });
  await request('send_message', { channel: CHANNEL, body: BODY });
  await request('send_message', { channel: CHANNEL, body: FENCED });
  ws.close();
});

/** Imitates Scope's bridge; records resolve calls and navigations on window. */
async function installBridge(page: Page) {
  await page.addInitScript((entities) => {
    const w = window as any;
    w.__resolveCalls = [];
    w.__navigated = [];
    w.__WORKFORT_ENTITIES__ = {
      async resolve(ids: string[], opts?: { fort?: string }) {
        w.__resolveCalls.push({ ids, opts });
        return Object.fromEntries(ids.filter((id) => entities[id]).map((id) => [id, entities[id]]));
      },
      navigate(route: string) {
        w.__navigated.push(route);
      },
    };
  }, ENTITIES);
}

async function open(page: Page, theme = 'dark') {
  const { daemonAddr, adminToken } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${CHANNEL}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(page.locator('.sf-msg__text').first()).toContainText('shipped');
}

const text = (page: Page) => page.locator('.sf-msg__text').filter({ hasText: 'shipped' });

for (const theme of ['dark', 'light']) {
  test(`resolves IDs to pills beside mentions and channel refs (${theme})`, async ({ page }) => {
    await installBridge(page);
    await open(page, theme);
    const body = text(page);
    const pills = body.locator('a.sf-entity-pill');
    await expect(pills).toHaveCount(3);
    await expect(pills.nth(0)).toHaveText(ENTITIES[WI].title);
    await expect(pills.nth(0)).toHaveAttribute('href', ENTITIES[WI].route);
    await expect(pills.nth(1)).toHaveText(ENTITIES[DOC].title);
    await expect(pills.nth(2)).toHaveAttribute('href', ENTITIES[WI12].route);
    // One batched call for every ID on the page.
    const calls = await page.evaluate(() => (window as any).__resolveCalls);
    expect(calls).toHaveLength(1);
    expect([...calls[0].ids].sort()).toEqual([DOC, MISSING, WI, WI12].sort());

    // Omitted IDs stay raw (code stays code); multi-token code and links are untouched.
    await expect(body).toContainText(`Still raw: ${MISSING} and ${MISSING}`);
    const codes = body.locator('code');
    await expect(codes).toHaveText([MISSING, `flow items get ${WI}`]);
    const link = body.locator('a[href="https://example.com/x"]');
    await expect(link).toHaveText(WI);
    await expect(link.locator('a')).toHaveCount(0);
    await expect(page.locator('.sf-msg__text').filter({ hasText: WI }).locator('pre, void-code')).not.toHaveCount(0);
    await expect(page.locator('pre .sf-entity-pill, void-code .sf-entity-pill')).toHaveCount(0);

    // The long title is cut off on one line.
    const long = pills.nth(2);
    const title = long.locator('.sf-entity-pill__title');
    const box = await long.boundingBox();
    const mention = await body.locator('.sf-mention').first().boundingBox();
    expect(Math.abs(box!.height - mention!.height)).toBeLessThanOrEqual(2);
    expect(await title.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);

    // Same pill shape as a channel ref; enough contrast.
    await installColorHelpers(page);
    for (const pill of [pills.nth(0), pills.nth(1), long]) {
      const ratio = await pill.evaluate((el) => {
        const { rgba, over, bgOf, ratio } = window.__color;
        return ratio(over(rgba(getComputedStyle(el).color), bgOf(el)), bgOf(el));
      });
      expect(ratio).toBeGreaterThanOrEqual(4.5);
    }
    const [pillStyle, refStyle] = await Promise.all(
      [pills.nth(0), body.locator('.sf-channel-ref').first()].map((l) =>
        l.evaluate((el) => {
          const s = getComputedStyle(el);
          return [s.borderRadius, s.paddingLeft, s.fontWeight, s.lineHeight].join(' ');
        }),
      ),
    );
    expect(pillStyle).toBe(refStyle);

    await page.screenshot({ path: `/tmp/sf-entity-pills-${theme}.png` });
    await pills.nth(0).hover();
    const tip = page.locator('.sf-entity-tooltip void-tooltip-content').first();
    await expect(tip).toBeVisible();
    await expect(tip).toContainText(ENTITIES[WI].title);
    await expect(tip).toContainText(WI);
    await expect(tip).toContainText('In progress · sharkfin-sdlc');
    // Let the tooltip finish fading in for the picture.
    await page.waitForTimeout(400);
    await page.screenshot({ path: `/tmp/sf-entity-pills-${theme}-tooltip.png` });
  });
}

test('a primary click navigates through Scope; a modified click is a plain link', async ({ page }) => {
  await installBridge(page);
  await open(page);
  const pill = text(page).locator('a.sf-entity-pill').first();
  await expect(pill).toBeVisible();
  await pill.click();
  expect(await page.evaluate(() => (window as any).__navigated)).toEqual([ENTITIES[WI].route]);

  // Let the native link through, but keep the page here.
  await page.evaluate(() => {
    (window as any).__native = [];
    window.addEventListener('click', (e) => {
      (window as any).__native.push(e.defaultPrevented);
      e.preventDefault();
    });
  });
  await pill.click({ modifiers: ['ControlOrMeta'] });
  expect(await page.evaluate(() => (window as any).__navigated)).toHaveLength(1);
  expect(await page.evaluate(() => (window as any).__native)).toEqual([false]);
});

test('standalone Sharkfin shows raw IDs and asks nothing', async ({ page }) => {
  await open(page);
  const body = text(page);
  await expect(body).toContainText(`shipped ${WI} for`);
  await page.waitForTimeout(200);
  await expect(page.locator('.sf-entity-pill')).toHaveCount(0);
  await expect(body.locator('code').first()).toHaveText(DOC);
});

test('pills do not overflow a phone-width window', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 740 });
  await installBridge(page);
  await open(page);
  await expect(text(page).locator('a.sf-entity-pill')).toHaveCount(3);
  const overflow = await page.evaluate(() => {
    const el = document.querySelector('.sf-msg__text')!;
    return { doc: document.documentElement.scrollWidth - window.innerWidth, msg: el.scrollWidth - el.clientWidth };
  });
  expect(overflow.doc).toBeLessThanOrEqual(0);
  expect(overflow.msg).toBeLessThanOrEqual(0);
  for (const pill of await text(page).locator('a.sf-entity-pill').all()) {
    const box = (await pill.boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(375);
  }
});
