// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import type { MessageStats, MessageStatsDays, MessageStatsTotal } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatCalendarDate, formatHourOfDay, statsTimeZone } from '../lib/date';
import { navUrl } from '../lib/nav-history';
import { voidEvents } from '../lib/void-events';

const RANGES: MessageStatsDays[] = [7, 30, 90];

const count = (n: number) => n.toLocaleString();

/** The change as `+12` or `−3`. */
function change({ count: now, previous }: MessageStatsTotal): string {
  return now < previous ? `−${count(previous - now)}` : `+${count(now - previous)}`;
}

/** The day with the most messages as `Peak: Dec 17 · 2,240`, the first one on a tie; nothing when no day has any. */
function peakDay(daily: MessageStats['daily']): string | undefined {
  const top = daily.reduce<MessageStats['daily'][number] | undefined>((a, b) => (a && a.count >= b.count ? a : b), undefined);
  return top && top.count > 0 ? `Peak: ${formatCalendarDate(top.date)} · ${count(top.count)}` : undefined;
}

/** Each kind of sender with its count, and its bar's length as a share of the longest. */
function senderBars({ people, agents, services }: MessageStats['senders']) {
  const most = Math.max(people, agents, services);
  return [
    { name: 'People', count: people },
    { name: 'Agents', count: agents },
    { name: 'Services', count: services },
  ].map((sender) => ({ ...sender, share: most > 0 ? sender.count / most : 0 }));
}

interface StatsPageProps {
  /** The name to show for a channel. */
  channelLabel: (name: string) => string;
  onSelectChannel: (name: string) => void;
}

/** Message counts of the whole server. The server does the counting; no message is loaded here. */
export function StatsPage(props: StatsPageProps) {
  const [days, setDays] = createSignal<MessageStatsDays>(30);
  const [stats, setStats] = createSignal<MessageStats | null>(null);
  const [failed, setFailed] = createSignal(false);
  // Only the latest request may show its answer.
  let latest = 0;
  onCleanup(() => {
    latest = -1;
  });

  async function load(range: MessageStatsDays, timeZone: string) {
    const request = ++latest;
    setFailed(false);
    try {
      const next = await getClient().messageStats({ days: range, timeZone });
      if (request === latest) setStats(next);
    } catch {
      if (request !== latest) return;
      setStats(null);
      setFailed(true);
    }
  }

  createEffect(
    () => ({ range: days(), timeZone: statsTimeZone() }),
    ({ range, timeZone }) => {
      void load(range, timeZone);
    },
  );

  const chart = (name: string, values: number[], labels: string[]) => ({ series: [{ name, values }], labels });
  /** Only for a Scope whose Voidable is older than 0.61: its charts draw every label, so the style sheet hides those that would overlap. */
  const labelStep = (s: MessageStats) => (s.days > 30 ? '15' : s.days > 7 ? '5' : undefined);
  const dates = (s: MessageStats) => s.daily.map((d) => formatCalendarDate(d.date));

  return (
    <>
      <div class="sf-main__header">
        <span class="sf-main__channel-name">Stats</span>
        <void-spacer />
        <void-segmented-control
          size="sm"
          aria-label="Range"
          value={String(days())}
          ref={voidEvents('void-segmented-control', {
            'void-change': (e) => {
              const next = RANGES.find((r) => String(r) === e.detail.value);
              if (next) setDays(next);
            },
          })}
        >
          <For each={RANGES}>
            {(r) => <void-segmented-control-item value={String(r)}>{`${r} days`}</void-segmented-control-item>}
          </For>
        </void-segmented-control>
      </div>
      <void-divider />
      <div class="sf-stats" role="region" aria-label="Message statistics" tabindex="0">
        <Show when={failed()}>
          <void-empty>
            <h3>Stats couldn't be loaded</h3>
            <p>Check your connection and try again.</p>
            <void-button
              class="sf-stats__retry"
              ref={voidEvents('void-button', { 'void-click': () => void load(days(), statsTimeZone()) })}
            >
              Try again
            </void-button>
          </void-empty>
        </Show>
        <Show when={!failed() && !stats()}>
          <div class="sf-stats__loading">
            <void-spinner size="lg" aria-label="Loading stats" />
          </div>
        </Show>
        <Show when={stats()}>
          {(s) => (
            <div class="sf-stats__content">
              <div class="sf-stats__totals">
                <void-stat
                  label="Today"
                  value={count(s().totals.today.count)}
                  delta={change(s().totals.today)}
                  trend="flat"
                  description="compared with this time yesterday"
                />
                <void-stat
                  label="This week"
                  value={count(s().totals.week.count)}
                  delta={change(s().totals.week)}
                  trend="flat"
                  description="compared with this time last week"
                />
                <void-stat
                  label="All time"
                  value={count(s().totals.allTime.count)}
                  delta={change(s().totals.allTime)}
                  trend="flat"
                  description={`in the last ${s().days} days`}
                />
              </div>
              <div class="sf-stats__grid">
                <void-card variant="bordered">
                  <void-card-header>
                    <void-card-title>Messages per day</void-card-title>
                    <Show when={peakDay(s().daily)}>{(peak) => <span class="sf-stats__peak">{peak()}</span>}</Show>
                  </void-card-header>
                  <void-card-body>
                    <void-bar-chart
                      data-label-step={labelStep(s())}
                      aria-label={`Messages per day, last ${s().days} days`}
                      stagger={0}
                      prop:data={chart('Messages', s().daily.map((d) => d.count), dates(s()))}
                    />
                  </void-card-body>
                </void-card>
                <void-card variant="bordered">
                  <void-card-header>
                    <void-card-title>All messages</void-card-title>
                  </void-card-header>
                  <void-card-body>
                    <void-line-chart
                      data-label-step={labelStep(s())}
                      aria-label={`All messages up to each day, last ${s().days} days`}
                      prop:data={chart('All messages', s().daily.map((d) => d.total), dates(s()))}
                    />
                  </void-card-body>
                </void-card>
                <void-card variant="bordered">
                  <void-card-header>
                    <void-card-title>By hour of the day</void-card-title>
                  </void-card-header>
                  <void-card-body>
                    <void-bar-chart
                      data-label-step="3"
                      aria-label={`Messages per hour of the day, last ${s().days} days`}
                      stagger={0}
                      prop:data={chart('Messages', s().hourly, s().hourly.map((_, hour) => formatHourOfDay(hour)))}
                    />
                  </void-card-body>
                </void-card>
                <void-card variant="bordered">
                  <void-card-header>
                    <void-card-title>People and agents</void-card-title>
                  </void-card-header>
                  <void-card-body>
                    {/* Voidable's bar chart has no horizontal form. */}
                    <ul
                      class="sf-stats__senders"
                      aria-label={`Messages from people, agents and services, last ${s().days} days`}
                    >
                      <For each={senderBars(s().senders)}>
                        {(sender) => (
                          <li>
                            <span>{sender.name}</span>
                            <span class="sf-stats__sender-value">
                              <span
                                class="sf-stats__sender-bar"
                                data-empty={sender.count === 0 ? '' : undefined}
                                style={{ width: `${sender.share * 100}%` }}
                                aria-hidden="true"
                              />
                              <span class="sf-stats__sender-count">{count(sender.count)}</span>
                            </span>
                          </li>
                        )}
                      </For>
                    </ul>
                  </void-card-body>
                </void-card>
                <void-card variant="bordered" class="sf-stats__channels">
                  <void-card-header>
                    <void-card-title>Busiest channels</void-card-title>
                  </void-card-header>
                  <void-card-body>
                    <Show
                      when={s().channels.length > 0}
                      fallback={<p class="sf-muted">No messages in channels you can read.</p>}
                    >
                      <void-table compact inset aria-label={`Busiest channels, last ${s().days} days`}>
                        <table>
                          <thead>
                            <tr>
                              <th>Channel</th>
                              <th data-align="end">Messages</th>
                            </tr>
                          </thead>
                          <tbody>
                            <For each={s().channels}>
                              {(ch) => (
                                <tr>
                                  <td>
                                    <a
                                      href={navUrl({ view: 'channel', channel: ch.name }, window.location)}
                                      onClick={(e) => {
                                        // Leave "open in a new tab" to the browser.
                                        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                                        e.preventDefault();
                                        props.onSelectChannel(ch.name);
                                      }}
                                    >
                                      {`#${props.channelLabel(ch.name)}`}
                                    </a>
                                  </td>
                                  <td>{count(ch.count)}</td>
                                </tr>
                              )}
                            </For>
                          </tbody>
                        </table>
                      </void-table>
                    </Show>
                  </void-card-body>
                </void-card>
              </div>
              <p class="sf-stats__note sf-muted">
                Counts include private channels and direct messages. Days and hours are in {s().timeZone}.
              </p>
            </div>
          )}
        </Show>
      </div>
    </>
  );
}
