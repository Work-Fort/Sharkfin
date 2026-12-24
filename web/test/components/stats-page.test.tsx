// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import type { MessageStats } from '@workfort/sharkfin-client';
import { flushPromises } from '../helpers';

const h = vi.hoisted(() => ({ messageStats: vi.fn() }));
vi.mock('../../src/client', () => ({ getClient: () => ({ messageStats: h.messageStats }) }));

import { StatsPage } from '../../src/components/stats-page';
import { syncHostHourCycle, syncHostTimeZone } from '../../src/lib/date';

function stats(days = 30, over: Partial<MessageStats> = {}): MessageStats {
  return {
    days,
    timeZone: 'America/Edmonton',
    totals: {
      today: { count: 1234, previous: 1000 },
      week: { count: 50, previous: 80 },
      allTime: { count: 98765, previous: 98765 },
    },
    daily: [
      { date: '2026-12-23', count: 7, total: 40 },
      { date: '2026-12-24', count: 0, total: 40 },
    ],
    hourly: Array.from({ length: 24 }, (_, i) => i),
    channels: [
      { uuid: 'u-dev', name: 'dev', count: 30 },
      { uuid: 'u-ops', name: 'ops', count: 4 },
    ],
    senders: { people: 5, agents: 60, services: 2 },
    ...over,
  };
}

let dispose: (() => void) | undefined;
let el: HTMLElement;
const win = window as unknown as Record<string, unknown>;

afterEach(() => {
  dispose?.();
  dispose = undefined;
  el?.remove();
  h.messageStats.mockReset();
  delete win.__WORKFORT_HOUR_CYCLE__;
  delete win.__WORKFORT_TIME_ZONE__;
  syncHostHourCycle();
  syncHostTimeZone();
});

async function mount(onSelectChannel = vi.fn()) {
  el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => <StatsPage channelLabel={(n) => (n === 'dev' ? 'Development' : n)} onSelectChannel={onSelectChannel} />,
    el,
  );
  await flushPromises();
  await flushPromises();
  return onSelectChannel;
}

const chart = (label: string) => {
  const found = [...el.querySelectorAll('void-bar-chart, void-line-chart')].find((c) =>
    c.getAttribute('aria-label')?.startsWith(label),
  );
  expect(found, label).toBeTruthy();
  return (found as unknown as { data: { labels: string[]; series: { name: string; values: number[] }[] } }).data;
};
const stat = (label: string) => el.querySelector(`void-stat[label="${label}"]`)!;

describe('StatsPage', () => {
  it('shows the totals with their change from the previous period', async () => {
    h.messageStats.mockResolvedValue(stats());
    await mount();
    expect(stat('Today').getAttribute('value')).toBe((1234).toLocaleString());
    expect(stat('Today').getAttribute('delta')).toBe('+234');
    expect(stat('This week').getAttribute('delta')).toBe('−30');
    expect(stat('All time').getAttribute('delta')).toBe('+0');
    expect(stat('All time').getAttribute('description')).toContain('30 days');
  });

  it('gives every chart its numbers and a name', async () => {
    h.messageStats.mockResolvedValue(stats());
    await mount();
    expect(chart('Messages per day').series[0].values).toEqual([7, 0]);
    expect(chart('All messages').series[0].values).toEqual([40, 40]);
    expect(chart('Messages per hour').series[0].values).toHaveLength(24);
    const senders = chart('Messages from people');
    expect(senders.labels).toEqual(['People', 'Agents', 'Services']);
    expect(senders.series[0].values).toEqual([5, 60, 2]);
  });

  it("writes the hours in the host's 12 or 24-hour format", async () => {
    h.messageStats.mockResolvedValue(stats());
    win.__WORKFORT_HOUR_CYCLE__ = 'h23';
    syncHostHourCycle();
    await mount();
    expect(chart('Messages per hour').labels[15]).toBe('15:00');
    win.__WORKFORT_HOUR_CYCLE__ = 'h12';
    syncHostHourCycle();
    await flushPromises();
    expect(chart('Messages per hour').labels[15]).toMatch(/^3\sPM$/);
  });

  it('links the busiest channels', async () => {
    h.messageStats.mockResolvedValue(stats());
    const onSelect = await mount();
    const links = [...el.querySelectorAll<HTMLAnchorElement>('.sf-stats__channels a')];
    expect(links.map((a) => a.textContent)).toEqual(['#Development', '#ops']);
    expect(links[1].getAttribute('href')).toBe('/?channel=ops');
    links[1].click();
    expect(onSelect).toHaveBeenCalledWith('ops');
  });

  it("asks for the chosen range in the viewer's time zone, and ignores a late answer for another range", async () => {
    win.__WORKFORT_TIME_ZONE__ = 'Asia/Tokyo';
    syncHostTimeZone();
    h.messageStats.mockResolvedValueOnce(stats());
    await mount();
    expect(h.messageStats).toHaveBeenLastCalledWith({ days: 30, timeZone: 'Asia/Tokyo' });

    let late!: (s: MessageStats) => void;
    h.messageStats.mockReturnValueOnce(new Promise((r) => (late = r)));
    h.messageStats.mockResolvedValueOnce(stats(7, { daily: [{ date: '2026-12-24', count: 77, total: 77 }] }));
    const range = el.querySelector('void-segmented-control')!;
    for (const value of ['90', '7']) {
      range.dispatchEvent(new CustomEvent('void-change', { detail: { value } }));
      await flushPromises();
    }
    expect(h.messageStats).toHaveBeenLastCalledWith({ days: 7, timeZone: 'Asia/Tokyo' });
    late(stats(90));
    await flushPromises();
    expect(chart('Messages per day').series[0].values).toEqual([77]);
  });

  it('says so when there are no messages in any channel', async () => {
    h.messageStats.mockResolvedValue(stats(30, { channels: [] }));
    await mount();
    expect(el.textContent).toContain('No messages in channels you can read');
  });

  it('offers to try again after an error', async () => {
    h.messageStats.mockRejectedValueOnce(new Error('HTTP 500'));
    await mount();
    expect(el.textContent).toContain("Stats couldn't be loaded");
    h.messageStats.mockResolvedValueOnce(stats());
    el.querySelector('.sf-stats__retry')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    await flushPromises();
    expect(stat('Today')).toBeTruthy();
  });
});
