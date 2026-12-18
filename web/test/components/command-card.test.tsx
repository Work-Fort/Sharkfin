// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { CommandCard, CommandCardRow } from '../../src/components/command-card';
import { Message } from '../../src/components/message';
import { formatLocalizedTimestamp } from '../../src/lib/date';
import { buildCommandCardMetadata, quotasSummary, type QuotasResult } from '../../src/lib/commands';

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
      `resets ${formatLocalizedTimestamp(new Date(RESET_MS).toISOString().replace('.000Z', 'Z'))}`,
    );
    expect(rows[1].querySelector('.sf-quotas__resets')?.textContent).toBe(`resets ${formatLocalizedTimestamp('2026-12-21T00:00:00Z')}`);
    expect(rows[2].querySelector('.sf-quotas__resets')).toBeNull();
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
