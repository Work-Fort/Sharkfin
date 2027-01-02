// The read-only cards of services: what they look like in both themes, on a laptop and on a phone. With
// SERVICE_CARD_SHOTS_DIR set, it also saves pictures of them.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { join } from 'path';
import { getConfig, WEB_ROOT } from './scope-host';

const SHOTS = process.env.SERVICE_CARD_SHOTS_DIR;
const SIZES = { laptop: { width: 1440, height: 900 }, phone: { width: 390, height: 844 } };
const RUN = 'https://example.com/runs/7';
const LONG_TITLE =
  'Move the shared storage of every project into the sidebar, keep the old addresses working, and say in plain words what happens to files that nobody has opened for a year';

const LONG_COMMENT = [
  'Checked the whole chain. **Nothing in the launch waits for this**, so moving it to Saturday or Sunday is fine.',
  ...Array.from({ length: 6 }, (_, i) => `- **Point ${i + 1}:** only turning on the local sign-in, which does not touch the launch itself and can be undone.`),
  '',
  'The last paragraph has a [link](https://example.com/last) and ends here.',
].join('\n');

const failed = (n: number) =>
  Array.from({ length: n }, (_, i) => ({
    tone: 'danger', icon: 'x_circle', label: ['image', 'unit tests', 'browser tests'][i] ?? `check ${i + 1}`, action_label: 'See the log', url: `${RUN}/${i}`,
  }));

type Post = { mentions?: string[]; body?: string; card: object };

const FULL: Post[] = [
  {
    mentions: ['alice'],
    card: {
      layout: 'full', tone: 'info', icon: 'inbox', title: 'Ready for review', subtitle: 'Adjutant · wi_8ebabfb8', summary: 'Update the tools and packages',
      notice: { tone: 'warning', icon: 'alert_triangle', text: 'Changes 4 files of the tests' }, action: { label: 'Open', url: '/flow/items/wi_8ebabfb8' },
    },
  },
  {
    mentions: ['alice'],
    card: {
      layout: 'full', tone: 'danger', icon: 'circle_x', title: 'Checks failed', subtitle: 'Compute · wi_5edf8db9', summary: 'Move shared storage to the sidebar',
      items: failed(1), action: { label: 'Open run', url: RUN },
    },
  },
  {
    card: {
      layout: 'full', tone: 'accent', icon: 'rocket', title: 'Version 0.201.2 is out', subtitle: 'Workflows',
      summary: 'Approval cards no longer show technical text.', action: { label: 'Release notes', url: 'https://example.com/notes' },
    },
  },
  {
    card: {
      layout: 'full', tone: 'warning', icon: 'alert_triangle', title: 'Work could not start', subtitle: 'Compute · wi_5edf8db9',
      summary: 'Move shared storage to the sidebar', detail: 'Compute did not answer for 30 minutes.', action: { label: 'Open', url: '/flow/items/wi_5edf8db9' },
    },
  },
];
const LIMITS: Post[] = [
  {
    card: {
      layout: 'full', tone: 'danger', icon: 'circle_x', title: 'Checks failed', subtitle: 'Compute · wi_5edf8db9', summary: LONG_TITLE,
      items: failed(10), action: { label: 'Open run', url: RUN },
    },
  },
  { card: { layout: 'slim', tone: 'accent', icon: 'git_merge', title: `Merged: ${LONG_TITLE}`, context_label: 'Infrastructure', action: { url: '/flow/items/wi_1' } } },
];
const COMMENTS: Post[] = [
  {
    mentions: ['admin', 'alice'],
    card: {
      layout: 'comment', actor: { username: 'workfort-lead', verb: 'commented' }, subtitle: 'Run the sign-in test for Claude, Antigravity and Copilot',
      markdown: '@admin (cc @alice) Checked the whole chain. Nothing in the launch waits for this, so moving it is fine.\n\n- **What it still holds up:** only turning on the local sign-in.\n- **What it does not touch:** the launch itself.',
      action: { label: 'Open comment', url: '/flow/items/wi_3c4bca27' }, ref_label: 'wi_3c4bca27',
    },
  },
  {
    card: {
      layout: 'comment', actor: { username: 'sam', display_name: 'Sam', verb: 'reviewed' }, subtitle: LONG_TITLE, markdown: LONG_COMMENT,
      notice: { icon: 'paperclip', text: '2 attachments' }, action: { label: 'Open comment', url: '/flow/items/wi_3c4bca27' }, ref_label: 'wi_3c4bca27',
    },
  },
];
const SLIM: Post[] = (
  [
    ['success', 'check_circle', 'Checks passed on master', 'Adjutant'],
    ['accent', 'git_merge', 'Merged: Update the tools and packages', 'Adjutant'],
    ['info', 'play', 'Started: Show names in color', 'Workflows'],
    ['info', 'lock_open', 'Can start now: Support many agents', 'Compute'],
    ['success', 'server', 'Done and checked: Put version 0.201.2 live', 'Infrastructure'],
    ['neutral', 'pause_circle', 'Waiting: Turn on the test machine, which nobody can do from here', 'Infrastructure'],
  ] as const
).map(([tone, icon, title, context_label]) => ({ card: { layout: 'slim', tone, icon, title, context_label, action: { label: 'Open', url: '/flow/items/wi_1' } } }));

async function api(path: string, authorization: string, body: object): Promise<any> {
  const res = await fetch(`http://${getConfig().daemonAddr}${path}`, {
    method: 'POST',
    headers: { Authorization: authorization, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${path}: ${res.status} ${await res.text()}`);
  return res.json();
}

/** A new channel with these messages from a service, open in the browser. */
async function open(page: Page, name: string, posts: Post[], size: { width: number; height: number }) {
  const admin = `Bearer ${getConfig().adminToken}`;
  const channel = `cards-${name}-${Date.now().toString(36)}`;
  await api('/api/v1/channels', admin, { name: channel, public: true });
  const seqs: number[] = [];
  for (const { card, ...post } of posts) {
    const sent = await api(`/api/v1/channels/${channel}/messages`, 'ApiKey-v1 bridge-key', { body: 'The plain text', ...post, service_card: card });
    seqs.push(sent.seq);
  }
  await page.setViewportSize(size);
  await page.setExtraHTTPHeaders({ Authorization: admin });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-service-card-box')).toHaveCount(posts.length);
  return { channel, seqs, admin };
}

/** Slab comes with Scope: the page alone doesn't have it. */
const addSlab = (page: Page) =>
  page.addStyleTag({ path: join(WEB_ROOT, 'node_modules', '@voidable', 'theme', 'dist', 'skins', 'slab.css') });

async function shots(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  await addSlab(page);
  for (const [theme, skin] of [['dark', ''], ['light', ''], ['dark', 'slab']]) {
    await page.evaluate(([t, s]) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
      if (s) document.documentElement.dataset.voidSkin = s;
      else delete document.documentElement.dataset.voidSkin;
    }, [theme!, skin!]);
    await page.mouse.move(0, 0);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}${skin ? `-${skin}` : ''}.png` });
  }
}

const noOverflow = (page: Page) =>
  page.locator('.sf-service-card-box').evaluateAll((boxes) =>
    boxes.every((b) => b.scrollWidth <= b.clientWidth + 1 && b.getBoundingClientRect().right <= innerWidth && b.getBoundingClientRect().width <= 660),
  );

for (const [view, size] of Object.entries(SIZES)) {
  test(`full cards on a ${view}`, async ({ page }) => {
    const { channel, admin } = await open(page, `full-${view}`, FULL, size);
    const first = page.locator('.sf-msg', { has: page.locator('.sf-service-card') }).first();
    await expect(first.locator('.sf-service-pings .sf-mention')).toHaveText('@alice');
    await expect(first.locator('.sf-service-card__title')).toHaveText('Ready for review');
    await expect(first).not.toContainText('The plain text');
    // Heading and title are as large as the text of a message.
    const said = `Plain message ${Date.now()}`;
    await api(`/api/v1/channels/${channel}/messages`, admin, { body: said });
    const messageText = await page.locator('.sf-msg__text void-prose', { hasText: said }).evaluate((el) => getComputedStyle(el).fontSize);
    for (const part of ['title', 'summary']) await expect(first.locator(`.sf-service-card__${part}`)).toHaveCSS('font-size', messageText);
    // Where the work item's ID goes to a line of its own, no dot is left on either line.
    const parts = await first.locator('.sf-service-card__parts').evaluate((el) => {
      const [name, id] = [...el.children].map((c) => c.getBoundingClientRect());
      const dot = el.querySelector('.sf-service-card__dot')!.getBoundingClientRect();
      const left = el.getBoundingClientRect().left + parseFloat(getComputedStyle(el).fontSize);
      return { wrapped: id!.top > name!.top + 2, dotSeen: dot.right > left + 1 };
    });
    expect(parts.dotSeen).toBe(!parts.wrapped);
    if (view === 'laptop') expect(parts.wrapped).toBe(false);
    const badge = await first.locator('.sf-service-badge').boundingBox();
    expect([badge!.width, badge!.height]).toEqual([36, 36]);
    expect(await first.locator('.sf-service-card').evaluate((el) => getComputedStyle(el).padding)).toBe('16px');
    expect(await page.locator('.sf-service-card a').evaluateAll((all) => all.every((a) => getComputedStyle(a).textDecorationLine === 'none'))).toBe(true);
    expect(await noOverflow(page)).toBe(true);
    await shots(page, `full-${view}`);

    const corners = () => first.locator('.sf-service-card').evaluate((el) => getComputedStyle(el).borderRadius);
    await page.evaluate(() => delete document.documentElement.dataset.voidSkin);
    expect(await corners()).toBe('14px');
    await addSlab(page);
    await page.evaluate(() => (document.documentElement.dataset.voidSkin = 'slab'));
    expect(await corners()).toBe('0px');
  });

  test(`long texts and many failed checks on a ${view}`, async ({ page }) => {
    await open(page, `limits-${view}`, LIMITS, size);
    const rows = page.locator('.sf-service-card__row');
    await expect(rows).toHaveCount(4);
    if (view === 'phone') {
      const tops = await page.locator('.sf-service-card__parts > span').evaluateAll((all) => all.map((el) => el.getBoundingClientRect().top));
      expect(tops[1]).toBeGreaterThan(tops[0]! + 2);
    }
    await expect(rows.last().locator('a')).toHaveText('7 more');
    await expect(rows.last().locator('a')).toHaveAttribute('href', RUN);
    const title = page.locator('.sf-service-slim__title');
    const lines = await title.evaluate((el) => Math.round(el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)));
    expect(lines).toBe(view === 'phone' ? 2 : 1);
    await expect(page.locator('.sf-service-slim__context')).toBeVisible({ visible: view === 'laptop' });
    expect(await noOverflow(page)).toBe(true);
    await shots(page, `limits-${view}`);
  });

  test(`comment cards on a ${view}`, async ({ page }) => {
    const { channel, seqs, admin } = await open(page, `comment-${view}`, COMMENTS, size);
    const [short, long] = [page.locator('.sf-service-card').first(), page.locator('.sf-service-card').last()];
    await expect(page.locator('.sf-service-pings')).toHaveCount(0);
    await expect(short.locator('.sf-mention[data-self]')).toHaveText('@admin');
    await expect(short.locator('li')).toHaveCount(2);
    const text = await short.locator('void-prose').evaluate((el) => getComputedStyle(el).fontSize);
    await expect(short.locator('.sf-service-card__title')).toHaveCSS('font-size', text);
    const work = await long.locator('.sf-service-card__work').evaluate((el) => Math.round(el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)));
    expect(work).toBe(2);

    // Cut between two lines: no line of text lies across the edge.
    const cut = long.locator('.sf-service-card__cut');
    await expect(cut).toHaveAttribute('data-cut', '');
    const seen = await cut.evaluate((box) => {
      const edge = box.getBoundingClientRect().bottom;
      const walker = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
      const range = document.createRange();
      const tops = new Set<number>();
      let crossed = 0;
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        range.selectNodeContents(n);
        for (const r of range.getClientRects()) {
          if (!r.width) continue;
          if (r.top < edge - 2 && r.bottom > edge + 1) crossed++;
          if (r.bottom <= edge + 1) tops.add(Math.round(r.top / 4));
        }
      }
      return { lines: tops.size, crossed };
    });
    expect(seen).toEqual({ lines: 8, crossed: 0 });
    await api(`/api/v1/channels/${channel}/messages/${seqs[0]}/reactions`, admin, { emoji: '👍' });
    await expect(page.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
    const bar = (await page.locator('.sf-msg__reactions').boundingBox())!;
    const card = (await short.boundingBox())!;
    expect(bar.y).toBeGreaterThanOrEqual(card.y + card.height);
    await shots(page, `comment-${view}`);

    await long.getByRole('button', { name: 'Show more' }).click();
    await expect(cut).not.toHaveAttribute('data-cut');
    await expect(long.getByText('ends here')).toBeInViewport();
    await long.getByRole('button', { name: 'Show less' }).click();
    await expect(cut).toHaveAttribute('data-cut', '');
    // The keyboard opens it to show a link below the cut.
    await long.getByRole('link', { name: 'link' }).focus();
    await expect(cut).not.toHaveAttribute('data-cut');
    expect(await noOverflow(page)).toBe(true);
  });

  test(`slim lines on a ${view}`, async ({ page }) => {
    await open(page, `slim-${view}`, SLIM, size);
    await expect(page.locator('.sf-msg--service-slim .sf-msg__header')).toHaveCount(1);
    const boxes = await page.locator('a.sf-service-slim').evaluateAll((all) => all.map((a) => a.getBoundingClientRect().toJSON() as DOMRect));
    expect(boxes).toHaveLength(SLIM.length);
    for (const [i, b] of boxes.slice(1).entries()) expect(b.top - boxes[i]!.bottom).toBeLessThan(12);
    await expect(page.locator('.sf-service-slim__context').first()).toBeVisible({ visible: view === 'laptop' });
    expect(await noOverflow(page)).toBe(true);
    await shots(page, `slim-${view}`);
  });
}
