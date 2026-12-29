// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { CommandCard, CommandCardRow } from '../../src/components/command-card';
import { Message } from '../../src/components/message';
import { formatLocalizedTimestamp, syncHostHourCycle, syncHostTimeZone } from '../../src/lib/date';
import { createSignal, flush } from 'solid-js';
import {
  buildCommandCardMetadata,
  quotasSummary,
  type ArmoryApp,
  type ArmoryResult,
  type MarkdownResult,
  type QuotasResult,
} from '../../src/lib/commands';

const disposers: Array<() => void> = [];
function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}
afterEach(() => {
  while (disposers.length) disposers.pop()?.();
  delete (window as any).__WORKFORT_ENTITIES__;
});

const RESET_MS = Date.UTC(2026, 11, 18, 15, 0);
const QUOTAS: QuotasResult = {
  ok: true,
  kind: 'quotas',
  title: 'LLM quotas',
  fetchedAt: '2026-12-18T10:00:00Z',
  data: {
    pools: [
      {
        id: 'p1', provider: 'anthropic', account: 'team-max', stale: true,
        windows: [
          { window: 'five_hour', shortLabel: '5h', percent: 42, pacePercent: 30, paceDelta: 12, paceStatus: 'over', resetsAt: RESET_MS },
          { window: 'seven_day', label: 'Weekly', percent: 10, pacePercent: 55, paceDelta: -45, paceStatus: 'under', resetsAt: '2026-12-21T00:00:00Z' },
          { window: 'opus', percent: 0, pacePercent: null, paceStatus: 'idle', active: false },
          { window: 'crit', percent: 97, pacePercent: 60, paceStatus: 'critical' },
          { window: 'on', percent: 50, pacePercent: 50, paceStatus: 'on' },
        ],
      },
      { id: 'p2', provider: 'openrouter', account: 'shared', windows: [] },
    ],
  },
};

describe('CommandCard /quotas', () => {
  const NOW = Date.UTC(2026, 11, 18, 10, 0);
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: NOW });
  });
  afterEach(() => {
    vi.useRealTimers();
    delete (window as any).__WORKFORT_TIME_ZONE__;
    delete (window as any).__WORKFORT_HOUR_CYCLE__;
    syncHostTimeZone();
    syncHostHourCycle();
  });

  it("shows Allot's Antigravity windows by full name, with when each resets in local time", () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'America/Edmonton';
    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h12';
    syncHostTimeZone();
    syncHostHourCycle();
    // In June, Edmonton is UTC-6 both before and after its 2026 rule change, whatever zone data Node has.
    const JUNE = Date.UTC(2026, 5, 18, 10, 0);
    vi.setSystemTime(JUNE);
    const MIN = 60_000;
    const agy: QuotasResult = {
      ...QUOTAS,
      data: {
        pools: [
          {
            id: 'agy', provider: 'antigravity', account: 'kaz',
            windows: [
              { window: 'agy.gemini.5h', label: 'gemini 5-hour', shortLabel: 'g-5h', percent: 30, active: true, resetsAt: JUNE + 192 * MIN },
              { window: 'agy.gemini.weekly', label: 'gemini weekly', shortLabel: 'g-wk', percent: 12, active: true, resetsAt: JUNE + (7 * 24 - 1) * 60 * MIN },
              { window: 'agy.other.5h', label: 'claude/gpt 5-hour', shortLabel: '3p-5h', percent: 0, active: false, paceStatus: 'idle', resetsAt: 0 },
              { window: 'agy.other.weekly', label: 'claude/gpt weekly', shortLabel: '3p-wk', percent: 5, active: true, resetsAt: JUNE + 4 * MIN },
            ],
          },
        ],
      },
    };
    const el = renderInto(() => <CommandCard command="quotas" result={agy} />);
    const texts = (sel: string) =>
      [...el.querySelectorAll('.sf-quotas__window')].map((r) => r.querySelector(sel)?.textContent?.replace(/\s/g, ' '));
    expect(texts('.sf-quotas__label')).toEqual(['gemini 5-hour', 'gemini weekly', 'claude/gpt 5-hour', 'claude/gpt weekly']);
    expect(el.querySelector('void-progress')?.getAttribute('aria-label')).toBe('gemini 5-hour 30% used');
    expect(texts('.sf-quotas__resets')).toEqual([
      'resets in 3 hours 12 minutes · 7:12 AM',
      'resets in 6 days 23 hours · Jun 25, 3:00 AM',
      undefined,
      'resets in 4 minutes · 4:04 AM',
    ]);

    // The countdown follows the clock while the card is on screen, and never goes negative.
    vi.advanceTimersByTime(2 * MIN);
    flush();
    expect(texts('.sf-quotas__resets')[3]).toBe('resets in 2 minutes · 4:04 AM');
    vi.advanceTimersByTime(5 * MIN);
    flush();
    expect(texts('.sf-quotas__resets')[3]).toBe('reset 4:04 AM');

    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h23';
    syncHostHourCycle();
    expect(texts('.sf-quotas__resets')[1]).toBe('resets in 6 days 22 hours · Jun 25, 03:00');
  });

  it('renders pools, windows, pace colours and targets, delta, localized resets and stale', () => {
    const el = renderInto(() => <CommandCard command="quotas" result={QUOTAS} />);
    const pools = el.querySelectorAll('.sf-quotas__pool');
    expect(pools).toHaveLength(2);
    expect(pools[0].querySelector('.sf-quotas__provider')?.textContent).toBe('anthropic');
    expect(pools[0].querySelector('.sf-quotas__account')?.textContent).toBe('team-max');
    const stale = pools[0].querySelector('void-badge');
    expect(stale?.textContent).toBe('stale');
    expect(stale?.getAttribute('color')).toBe('warning');
    expect(pools[1].querySelector('void-badge')).toBeNull();

    const rows = [...el.querySelectorAll('.sf-quotas__window')];
    expect(rows.map((r) => r.querySelector('.sf-quotas__label')?.textContent)).toEqual(['5h', 'Weekly', 'opus', 'crit', 'on']);
    expect(rows[0].querySelector('.sf-quotas__percent')?.textContent).toBe('42%');
    const bars = rows.map((r) => r.querySelector('void-progress') as any);
    expect(bars.map((b) => b.getAttribute('color'))).toEqual(['warning', 'success', 'default', 'error', 'info']);
    expect(bars[0].target).toBe(30);
    expect(bars[1].target).toBe(55);
    expect(bars[2].target).toBeUndefined(); // idle: null pace, inactive
    expect(String(bars[0].value ?? bars[0].getAttribute('value'))).toBe('42');
    expect(String(bars[0].max ?? bars[0].getAttribute('max'))).toBe('100');
    expect(rows[0].querySelector('.sf-quotas__delta')?.textContent).toBe('+12% vs pace');
    expect(rows[1].querySelector('.sf-quotas__delta')?.textContent).toBe('-45% vs pace');
    expect(rows[2].querySelector('.sf-quotas__delta')).toBeNull();
    expect(rows[0].querySelector('.sf-quotas__resets')?.textContent).toBe(
      `resets in 5 hours · ${formatLocalizedTimestamp(new Date(RESET_MS).toISOString().replace('.000Z', 'Z'))}`,
    );
    expect(rows[1].querySelector('.sf-quotas__resets')?.textContent).toBe(`resets in 2 days 14 hours · ${formatLocalizedTimestamp('2026-12-21T00:00:00Z')}`);
    expect(rows[2].querySelector('.sf-quotas__resets')).toBeNull();
  });

  it('shows idle Antigravity windows (resetsAt 0) without a resets pill', () => {
    const agy: QuotasResult = {
      ok: true,
      kind: 'quotas',
      title: 'LLM quotas',
      data: {
        pools: [
          {
            id: 'agy', provider: 'antigravity', account: 'kaz',
            windows: [
              { window: 'agy.gemini.5h', label: 'Gemini 5h', percent: 30, pacePercent: 50, paceStatus: 'under', active: true, resetsAt: RESET_MS },
              { window: 'agy.gemini.weekly', label: 'Gemini weekly', percent: 12, pacePercent: 20, paceStatus: 'under', active: true, resetsAt: '2026-12-21T00:00:00Z' },
              { window: 'agy.other.weekly', label: 'Other weekly', percent: 0, remaining: 100, pacePercent: null, paceStatus: 'idle', active: false, resetsAt: 0 },
              { window: 'agy.other.5h', percent: 0, remaining: 100, pacePercent: null, paceStatus: 'idle', active: false, resetsAt: 0 },
            ],
          },
        ],
      },
    };
    const el = renderInto(() => <CommandCard command="quotas" result={agy} />);
    const rows = [...el.querySelectorAll('.sf-quotas__window')];
    expect(rows.map((r) => r.querySelector('.sf-quotas__label')?.textContent)).toEqual([
      'Gemini 5h', 'Gemini weekly', 'Other weekly', 'agy.other.5h',
    ]);
    expect(rows[0].querySelector('.sf-quotas__resets')).not.toBeNull();
    expect(rows[1].querySelector('.sf-quotas__resets')).not.toBeNull();
    expect(rows[2].querySelector('.sf-quotas__resets')).toBeNull();
    expect(rows[3].querySelector('.sf-quotas__resets')).toBeNull();
    expect(rows[2].querySelector('.sf-quotas__percent')?.textContent).toBe('0%');
    expect(el.textContent).not.toMatch(/19(69|70)/);
  });

  it('handles empty pools', () => {
    const el = renderInto(() => <CommandCard command="quotas" result={{ ...QUOTAS, data: {} }} />);
    expect(el.querySelector('.sf-quotas__empty')?.textContent).toBe('No pools to show.');
  });

  it('hides the route link when route is omitted, shows it (via the entity bridge) when set', () => {
    const el = renderInto(() => <CommandCard command="quotas" result={QUOTAS} />);
    expect(el.querySelector('.sf-command-card__route')).toBeNull();
    const navigate = vi.fn();
    (window as any).__WORKFORT_ENTITIES__ = { resolve: async () => ({}), navigate };
    const el2 = renderInto(() => <CommandCard command="quotas" result={{ ...QUOTAS, route: '/forts/home/allot' }} />);
    const link = el2.querySelector('a.sf-command-card__route') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe('/forts/home/allot');
    link.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }));
    expect(navigate).toHaveBeenCalledWith('/forts/home/allot');
    const el3 = renderInto(() => <CommandCard command="quotas" result={{ ...QUOTAS, route: 'javascript:alert(1)' }} />);
    expect(el3.querySelector('.sf-command-card__route')).toBeNull();
  });
});

describe('CommandCard ephemeral chrome', () => {
  const buttons = (el: Element) =>
    [...el.querySelectorAll('.sf-command-card__foot void-button')].map((b) => b.textContent?.trim());

  it('shows Only visible to you, Refresh, Share and Dismiss and calls them', () => {
    const onRefresh = vi.fn();
    const onDismiss = vi.fn();
    const onShare = vi.fn();
    const el = renderInto(() => (
      <CommandCardRow id="c1" command="quotas" result={QUOTAS} onRefresh={onRefresh} onDismiss={onDismiss} onShare={onShare} />
    ));
    expect(el.querySelector('.sf-command-card__note')?.textContent).toBe('Only visible to you');
    expect(buttons(el)).toEqual(['Refresh', 'Share to channel', 'Dismiss']);
    for (const [cls, fn] of [['refresh', onRefresh], ['share', onShare], ['dismiss', onDismiss]] as const) {
      el.querySelector(`.sf-command-card__${cls}`)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(fn).toHaveBeenCalledTimes(1);
    }
    expect(el.querySelector('.sf-command-card__foot void-button[variant="ghost"]')).toBeTruthy();
  });

  it('omits Share when shareable is false and for errors', () => {
    const el = renderInto(() => (
      <CommandCard command="quotas" result={{ ...QUOTAS, shareable: false }} onRefresh={() => {}} onDismiss={() => {}} onShare={() => {}} />
    ));
    expect(buttons(el)).toEqual(['Refresh', 'Dismiss']);
    const err = renderInto(() => (
      <CommandCard command="quotas" result={{ ok: false, code: 'forbidden', message: 'No access to Allot' }} onRefresh={() => {}} onDismiss={() => {}} onShare={() => {}} />
    ));
    expect(buttons(err)).toEqual(['Refresh', 'Dismiss']);
    expect(err.querySelector('.sf-command-card__error')?.textContent).toContain('No access to Allot');
    expect(err.querySelector('.sf-command-card__error void-badge')?.textContent).toBe('forbidden');
  });

  it('shows a spinner while loading', () => {
    const el = renderInto(() => <CommandCard command="quotas" loading />);
    expect(el.querySelector('.sf-command-card__loading void-spinner')).toBeTruthy();
  });
});

describe('Message with metadata.command_card', () => {
  it('renders a shared snapshot without controls', () => {
    const body = quotasSummary(QUOTAS);
    const metadata = buildCommandCardMetadata('quotas', QUOTAS, body);
    const el = renderInto(() => <Message from="kazw" body={body} sentAt="2026-12-18T10:01:00Z" metadata={metadata} />);
    const card = el.querySelector('.sf-command-card--snapshot');
    expect(card).toBeTruthy();
    expect(card!.querySelector('.sf-command-card__time')?.textContent).toBe(`Snapshot · ${formatLocalizedTimestamp('2026-12-18T10:00:00Z')}`);
    expect(card!.querySelectorAll('.sf-quotas__pool')).toHaveLength(2);
    expect(card!.querySelector('void-button')).toBeNull();
    expect(card!.querySelector('.sf-command-card__note')).toBeNull();
  });

  it('falls back to the body when command_card is malformed', () => {
    const el = renderInto(() => (
      <Message from="kazw" body="fallback body" sentAt="2026-12-18T10:01:00Z" metadata={{ command_card: { version: 1, command: 'quotas', kind: 'quotas', data: 'x' } }} />
    ));
    expect(el.querySelector('.sf-command-card')).toBeNull();
    expect(el.querySelector('.sf-msg__text')?.textContent).toContain('fallback body');
  });

  it('renders a shared markdown result', () => {
    const metadata = buildCommandCardMetadata('help', { ok: true, kind: 'markdown', title: 'Help', body: '**bold** text' }, 'x');
    const el = renderInto(() => <Message from="kazw" body="x" sentAt="2026-12-18T10:01:00Z" metadata={metadata} />);
    expect(el.querySelector('.sf-command-card__md strong')?.textContent).toBe('bold');
  });
});

const ARMORY_APPS: ArmoryApp[] = [
  {
    id: 'flow', name: 'flow', label: 'Flow', version: '1.4.0', tagline: 'Work items and pipelines', category: 'Workflow',
    author: 'WorkFort', license: 'Apache-2.0', iconUrl: '/icons/flow.svg', status: 'installed', compatible: true,
    openRoute: '/forts/home/flow', installRoute: '/forts/home/armory/flow',
    commands: [{ name: 'workitem', description: 'Open a work item', usage: '/workitem <id>' }],
  },
  {
    id: 'allot', name: 'allot', version: 'v0.3.0', tagline: 'LLM quota tracking', category: 'Ops', author: 'Kazatronics',
    license: 'MIT', status: 'installed', compatible: true, installRoute: '/forts/home/armory/allot', commands: [],
  },
  {
    id: 'showrunner', name: 'showrunner', label: 'Show Runner', version: '2.0.0', tagline: 'Render episodes', category: 'Media',
    author: 'Kazatronics', license: 'Proprietary', iconUrl: 'javascript:alert(1)', status: 'available', compatible: true,
    installRoute: '/forts/home/armory/showrunner', commands: [{ name: 'render', description: 'Render a cut' }],
  },
  {
    id: 'legacy', name: 'legacy', version: '0.1.0', tagline: 'Old thing', category: 'Ops', author: 'Someone', license: 'MIT',
    status: 'available', compatible: false, incompatibleReason: 'Needs Scope v0.30+', installRoute: '/forts/home/armory/legacy',
  },
];
const ARMORY: ArmoryResult = {
  ok: true, kind: 'armory', query: '', categories: ['Workflow', 'Ops', 'Media'], storeRoute: '/forts/home/armory', apps: ARMORY_APPS,
};

describe('CommandCard /armory', () => {
  const rows = (el: Element) => [...el.querySelectorAll('.sf-armory__app')];
  const names = (el: Element) => rows(el).map((r) => r.querySelector('.sf-armory__name')?.textContent);
  const typeSearch = (el: Element, value: string) => {
    const input = el.querySelector('.sf-armory__search') as HTMLElement & { value: string };
    input.value = value;
    input.dispatchEvent(new CustomEvent('void-input', { detail: { value }, bubbles: true }));
  };
  const chip = (el: Element, label: string) =>
    [...el.querySelectorAll('.sf-armory__chip')].find((c) => c.textContent?.trim() === label) as HTMLElement;
  function withBridge() {
    const navigate = vi.fn();
    (window as any).__WORKFORT_ENTITIES__ = { resolve: async () => ({}), navigate };
    return navigate;
  }

  it('defaults the title to Equip your Fort and keeps a given one', () => {
    const el = renderInto(() => <CommandCard command="armory" result={ARMORY} />);
    expect(el.querySelector('.sf-command-card__title')?.textContent).toBe('Equip your Fort');
    expect(el.querySelector('.sf-command-card--ephemeral')).toBeTruthy();
    const el2 = renderInto(() => <CommandCard command="armory" result={{ ...ARMORY, title: 'Armory' }} />);
    expect(el2.querySelector('.sf-command-card__title')?.textContent).toBe('Armory');
  });

  it('renders rows with name, version, category and status badges, tagline and author · license', () => {
    const el = renderInto(() => <CommandCard command="armory" result={ARMORY} />);
    expect(names(el)).toEqual(['Flow', 'allot', 'Show Runner', 'legacy']);
    const flow = rows(el)[0];
    expect(flow.querySelector('.sf-armory__version')?.textContent).toBe('v1.4.0');
    expect(rows(el)[1].querySelector('.sf-armory__version')?.textContent).toBe('v0.3.0');
    expect(flow.querySelector('.sf-armory__category')?.textContent).toBe('Workflow');
    const status = flow.querySelector('.sf-armory__status')!;
    expect(status.textContent).toBe('Installed');
    expect(status.getAttribute('color')).toBe('success');
    expect(rows(el)[2].querySelector('.sf-armory__status')?.textContent).toBe('Available');
    expect(rows(el)[2].querySelector('.sf-armory__status')?.getAttribute('color')).toBe('default');
    expect(flow.querySelector('.sf-armory__tagline')?.textContent).toBe('Work items and pipelines');
    expect(flow.querySelector('.sf-armory__meta')?.textContent).toBe('WorkFort · Apache-2.0');
  });

  it('shows command pills when present and omits them when absent or empty', () => {
    const el = renderInto(() => <CommandCard command="armory" result={ARMORY} />);
    const pills = (i: number) => [...rows(el)[i].querySelectorAll('.sf-armory__cmd')];
    expect(pills(0).map((p) => p.textContent)).toEqual(['/workitem']);
    expect(pills(0)[0].getAttribute('title')).toBe('/workitem <id> — Open a work item');
    expect(pills(2)[0].getAttribute('title')).toBe('Render a cut');
    expect(rows(el)[1].querySelector('.sf-armory__cmds')).toBeNull();
    expect(rows(el)[3].querySelector('.sf-armory__cmds')).toBeNull();
  });

  it('has the four row action states', () => {
    const navigate = withBridge();
    const el = renderInto(() => <CommandCard command="armory" result={ARMORY} />);
    const action = (i: number) => rows(el)[i].querySelector('.sf-armory__action') as HTMLElement | null;
    // installed + openRoute: Open.
    expect(action(0)?.textContent?.trim()).toBe('Open');
    expect(action(0)?.getAttribute('variant')).toBe('outline');
    action(0)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(navigate).toHaveBeenLastCalledWith('/forts/home/flow');
    // installed headless: no button.
    expect(action(1)).toBeNull();
    // available + compatible: Equip.
    expect(action(2)?.textContent?.trim()).toBe('Equip');
    expect(action(2)?.getAttribute('variant')).toBe('filled');
    expect(action(2)?.hasAttribute('disabled')).toBe(false);
    action(2)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(navigate).toHaveBeenLastCalledWith('/forts/home/armory/showrunner');
    // available + incompatible: disabled Equip with the reason.
    expect(action(3)?.textContent?.trim()).toBe('Equip');
    expect(action(3)?.hasAttribute('disabled')).toBe(true);
    expect(action(3)?.getAttribute('title')).toBe('Needs Scope v0.30+');
    expect(rows(el)[3].querySelector('.sf-armory__reason')?.textContent).toBe('Needs Scope v0.30+');
    action(3)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(navigate).toHaveBeenCalledTimes(2);
  });

  it('rejects unsafe routes', () => {
    withBridge();
    const apps: ArmoryApp[] = [
      { ...ARMORY_APPS[0], openRoute: 'javascript:alert(1)' },
      { ...ARMORY_APPS[2], installRoute: '//evil.example/x' },
    ];
    const el = renderInto(() => <CommandCard command="armory" result={{ ...ARMORY, storeRoute: 'javascript:x', apps }} />);
    expect(rows(el)[0].querySelector('.sf-armory__action')).toBeNull();
    expect(rows(el)[1].querySelector('.sf-armory__action')).toBeNull();
    expect(el.querySelector('.sf-armory__store')).toBeNull();
  });

  it('shows a safe icon, falls back to a monogram on error, and never loads an unsafe one', () => {
    const el = renderInto(() => <CommandCard command="armory" result={ARMORY} />);
    const img = rows(el)[0].querySelector('img.sf-armory__icon') as HTMLImageElement;
    expect(img.getAttribute('src')).toBe('/icons/flow.svg');
    expect(img.getAttribute('referrerpolicy')).toBe('no-referrer');
    expect(rows(el)[0].querySelector('void-avatar')).toBeNull();
    img.dispatchEvent(new Event('error'));
    expect(rows(el)[0].querySelector('img')).toBeNull();
    const avatar = rows(el)[0].querySelector('void-avatar')!;
    expect(avatar.getAttribute('initials')).toBe('F');
    expect(avatar.getAttribute('alt')).toBe('Flow');
    // Unsafe and missing icons: monogram, no <img>.
    expect(rows(el)[2].querySelector('img')).toBeNull();
    expect(rows(el)[2].querySelector('void-avatar')?.getAttribute('initials')).toBe('SR');
    expect(rows(el)[1].querySelector('void-avatar')?.getAttribute('initials')).toBe('A');
  });

  it('pre-fills the search, filters live (incl. command names), combines with category chips, and shows an empty state', () => {
    const el = renderInto(() => <CommandCard command="armory" result={{ ...ARMORY, query: 'kazatronics' }} />);
    const input = el.querySelector('.sf-armory__search') as any;
    expect(input.tagName.toLowerCase()).toBe('void-input');
    expect(input.getAttribute('size')).toBe('sm');
    expect(input.value).toBe('kazatronics');
    expect(names(el)).toEqual(['allot', 'Show Runner']);
    typeSearch(el, 'WORKITEM');
    expect(names(el)).toEqual(['Flow']);
    typeSearch(el, '');
    expect(names(el)).toHaveLength(4);

    const chips = [...el.querySelectorAll('.sf-armory__chip')];
    expect(chips.map((c) => c.textContent?.trim())).toEqual(['All', 'Workflow', 'Ops', 'Media']);
    expect(chip(el, 'All').getAttribute('aria-pressed')).toBe('true');
    expect(chip(el, 'Ops').getAttribute('aria-pressed')).toBe('false');
    expect(chip(el, 'Ops').getAttribute('variant')).toBe('ghost');
    chip(el, 'Ops').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(chip(el, 'Ops').getAttribute('aria-pressed')).toBe('true');
    expect(chip(el, 'Ops').getAttribute('variant')).not.toBe('ghost');
    expect(names(el)).toEqual(['allot', 'legacy']);
    typeSearch(el, 'old');
    expect(names(el)).toEqual(['legacy']);
    typeSearch(el, 'flow');
    expect(names(el)).toEqual([]);
    expect(el.querySelector('.sf-armory__empty')?.textContent).toBe('No matching apps.');
    chip(el, 'All').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(names(el)).toEqual(['Flow']);
  });

  it('has Open full Armory, Refresh with the current search, Dismiss, and never Share', () => {
    const navigate = withBridge();
    const onRefresh = vi.fn();
    const onShare = vi.fn();
    const el = renderInto(() => (
      <CommandCardRow id="a1" command="armory" result={{ ...ARMORY, shareable: true } as any} onRefresh={onRefresh} onDismiss={() => {}} onShare={onShare} />
    ));
    expect(el.querySelector('.sf-command-card__note')?.textContent).toBe('Only visible to you');
    expect([...el.querySelectorAll('.sf-command-card__foot void-button')].map((b) => b.textContent?.trim())).toEqual([
      'Open full Armory', 'Refresh', 'Dismiss',
    ]);
    expect(el.querySelector('.sf-command-card__share')).toBeNull();
    expect(el.querySelector('a.sf-command-card__route')).toBeNull();
    const store = el.querySelector('.sf-armory__store') as HTMLElement;
    expect(store.getAttribute('variant')).toBe('ghost');
    const link = store.querySelector('a') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe('/forts/home/armory');
    // A modified click is left to the browser (new tab); a plain one navigates in Scope.
    const ctrl = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ctrlKey: true });
    link.dispatchEvent(ctrl);
    expect(ctrl.defaultPrevented).toBe(false);
    expect(navigate).not.toHaveBeenCalled();
    const plain = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    link.dispatchEvent(plain);
    expect(plain.defaultPrevented).toBe(true);
    expect(navigate).toHaveBeenCalledWith('/forts/home/armory');
    typeSearch(el, 'allot');
    el.querySelector('.sf-command-card__refresh')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onRefresh).toHaveBeenCalledWith('allot');
  });

  it('syncs the search box to a refreshed result', () => {
    const [result, setResult] = createSignal<ArmoryResult>({ ...ARMORY, query: 'flow' });
    const el = renderInto(() => <CommandCard command="armory" result={result()} />);
    expect((el.querySelector('.sf-armory__search') as any).value).toBe('flow');
    setResult({ ...ARMORY, query: 'allot', apps: ARMORY_APPS.map((a) => (a.id === 'showrunner' ? { ...a, status: 'installed' as const, openRoute: '/forts/home/sr' } : a)) });
    flush();
    expect((el.querySelector('.sf-armory__search') as any).value).toBe('allot');
    expect(names(el)).toEqual(['allot']);
  });
});

describe('CommandCard with a summary', () => {
  const NOW = Date.UTC(2026, 11, 29, 2, 0);
  const USAGE: MarkdownResult = {
    ok: true,
    kind: 'markdown',
    title: 'Usage',
    body: '**Weekly:** in Markdown',
    summary: {
      groups: [
        {
          title: 'Team plan', subtitle: 'Shared', stale: true,
          meters: [
            { label: 'Weekly', percent: 42.4, targetPercent: 60, detail: '<b>17</b> of **40** used', tone: 'success', resetsAt: '2026-12-29T05:12:00Z' },
            { label: 'Daily', percent: 0, targetPercent: 0, tone: 'info' },
            { label: 'Burst', percent: 81, detail: 'high', tone: 'warning' },
            { label: 'Spend', percent: 100, detail: 'limit reached', tone: 'danger' },
            { label: 'Other', percent: 5, tone: 'sparkly' },
            { label: 'Tokens', detail: '12k tokens used', tone: 'neutral' },
          ],
        },
        { title: 'Solo', meters: [] },
      ],
      observedAt: '2026-12-29T01:59:00Z',
      route: '/forts/home/usage',
    },
  };
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: NOW });
  });
  afterEach(() => {
    vi.useRealTimers();
  });
  const meters = (el: Element) => [...el.querySelectorAll('.sf-meters__meter')];

  it('draws groups, bars, targets and tones, with the texts as the service sent them', () => {
    const el = renderInto(() => <CommandCard command="usage" result={USAGE} />);
    const groups = [...el.querySelectorAll('.sf-meters__group')];
    expect(groups.map((g) => g.querySelector('.sf-meters__title')?.textContent)).toEqual(['Team plan', 'Solo']);
    expect(groups[0].querySelector('.sf-meters__subtitle')?.textContent).toBe('Shared');
    const stale = groups[0].querySelector('void-badge')!;
    expect([stale.textContent, stale.getAttribute('color'), stale.getAttribute('variant')]).toEqual(['stale', 'warning', 'outline']);
    expect(groups[1].querySelector('void-badge, .sf-meters__subtitle')).toBeNull();

    const bars = meters(el).map((m) => m.querySelector('void-progress') as any);
    expect(bars.map((b) => b?.getAttribute('color'))).toEqual(['success', 'info', 'warning', 'error', 'default', undefined]);
    expect(bars.slice(0, 5).map((b) => Number(b.value ?? b.getAttribute('value')))).toEqual([42.4, 0, 81, 100, 5]);
    expect(bars.slice(0, 3).map((b) => b.target)).toEqual([60, 0, undefined]);
    // Plain text, never HTML or Markdown; the percentage only stands in for a missing detail.
    expect(meters(el).map((m) => m.querySelector('.sf-meters__detail')?.textContent)).toEqual([
      '<b>17</b> of **40** used', '0%', 'high', 'limit reached', '5%', '12k tokens used',
    ]);
    expect(el.querySelector('.sf-meters b, .sf-meters strong, .sf-command-card__md')).toBeNull();
    expect(bars[2].getAttribute('aria-label')).toBe('Burst high');
    expect(el.querySelector('.sf-command-card__time')?.textContent).toBe(formatLocalizedTimestamp('2026-12-29T01:59:00Z'));
  });

  it('counts down to a reset every 30 seconds', () => {
    const el = renderInto(() => <CommandCard command="usage" result={USAGE} />);
    const resets = () => el.querySelector('.sf-meters__resets') as HTMLElement;
    const at = formatLocalizedTimestamp('2026-12-29T05:12:00Z');
    expect(resets().textContent).toBe(`resets in 3 hours 12 minutes · ${at}`);
    expect(resets().title).not.toBe('');
    expect(el.querySelectorAll('.sf-meters__resets')).toHaveLength(1);
    vi.advanceTimersByTime(30_000);
    flush();
    expect(resets().textContent).toBe(`resets in 3 hours 11 minutes · ${at}`);
    vi.advanceTimersByTime(4 * 3600_000);
    flush();
    expect(resets().textContent).toBe(`reset ${at}`);
  });

  it('opens its route in Scope and keeps Refresh, Share and Dismiss', () => {
    const navigate = vi.fn();
    (window as any).__WORKFORT_ENTITIES__ = { resolve: async () => ({}), navigate };
    const noop = () => {};
    const el = renderInto(() => <CommandCard command="usage" result={USAGE} onRefresh={noop} onShare={noop} onDismiss={noop} />);
    const link = el.querySelector('a.sf-command-card__route') as HTMLAnchorElement;
    expect(link.textContent).toBe('Open');
    link.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }));
    expect(navigate).toHaveBeenCalledWith('/forts/home/usage');
    expect([...el.querySelectorAll('.sf-command-card__foot void-button')].map((b) => b.textContent?.trim())).toEqual([
      'Refresh', 'Share to channel', 'Dismiss',
    ]);
    const unshareable = renderInto(() => <CommandCard command="usage" result={{ ...USAGE, shareable: false }} onShare={noop} />);
    expect(unshareable.querySelector('.sf-command-card__share')).toBeNull();
  });

  it.each([
    ['an out-of-range percentage', { groups: [{ title: 'G', meters: [{ label: 'M', percent: 101 }] }] }],
    ['a malformed structure', { groups: [{ title: 'G', meters: 'x' }] }],
    ['an unsafe route', { ...USAGE.summary!, route: 'https://evil.example/' }],
  ])('shows only the Markdown with %s, live and in a shared message', (_name, summary) => {
    const result = { ...USAGE, summary: summary as any };
    const live = renderInto(() => <CommandCard command="usage" result={result} />);
    const metadata = { command_card: { version: 1, command: 'usage', kind: 'markdown', body: USAGE.body, summary: summary as any } };
    const shared = renderInto(() => <Message from="kazw" body="x" sentAt="2026-12-29T02:00:00Z" metadata={metadata} />);
    for (const el of [live, shared]) {
      expect(el.querySelector('.sf-meters, void-progress, .sf-command-card__route')).toBeNull();
      expect(el.querySelector('.sf-command-card__md strong')?.textContent).toBe('Weekly:');
    }
  });

  it('draws a shared snapshot without controls, dated when the service read the values', () => {
    const metadata = JSON.parse(JSON.stringify(buildCommandCardMetadata('usage', USAGE, 'x')));
    const el = renderInto(() => <Message from="kazw" body="x" sentAt="2026-12-29T02:00:00Z" metadata={metadata} />);
    const card = el.querySelector('.sf-command-card--snapshot')!;
    expect(meters(card)).toHaveLength(6);
    expect(card.querySelector('.sf-command-card__time')?.textContent).toBe(`Snapshot · ${formatLocalizedTimestamp('2026-12-29T01:59:00Z')}`);
    expect(card.querySelector('.sf-meters__resets')?.textContent).toContain('resets in 3 hours 12 minutes');
    expect(card.querySelector('void-button')).toBeNull();
  });

  it('replaces the meters with the Markdown when a refresh brings an invalid summary, and back', () => {
    const [result, setResult] = createSignal<MarkdownResult>(USAGE);
    const el = renderInto(() => <CommandCard command="usage" result={result()} />);
    setResult({ ...USAGE, summary: { groups: [] } });
    flush();
    expect(el.querySelector('.sf-meters')).toBeNull();
    expect(el.querySelector('.sf-command-card__md')).not.toBeNull();
    setResult(USAGE);
    flush();
    expect(meters(el)).toHaveLength(6);
    expect(el.querySelector('.sf-command-card__md')).toBeNull();
  });
});
