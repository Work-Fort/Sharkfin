// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, flush } from 'solid-js';
import type { Channel, NotifyLevel } from '@workfort/sharkfin-client';
import { compareNames } from '../lib/channel-rank';
import { channelMatches } from '../lib/channel-tree';
import { voidEvents } from '../lib/void-events';
import type { NotifyChange } from '../stores/channels';

const LEVELS: ReadonlyArray<{ value: NotifyLevel; label: string; short: string }> = [
  { value: 'all', label: 'All messages', short: 'All' },
  { value: 'mentions', label: 'Mentions only', short: 'Mentions' },
  { value: 'none', label: 'Muted', short: 'Muted' },
];

type LevelFilter = 'any' | NotifyLevel | 'critical';

const LEVEL_FILTERS: ReadonlyArray<{ value: LevelFilter; label: string }> = [
  { value: 'any', label: 'Any' },
  { value: 'all', label: 'All messages' },
  { value: 'mentions', label: 'Mentions' },
  { value: 'none', label: 'Muted' },
  { value: 'critical', label: 'Critical' },
];

/** Rows drawn at first, and added by each "Show more". Filters and bulk changes cover every channel. */
const PAGE = 100;
/** Requests a bulk change has open at the same time. */
const BULK_CONCURRENCY = 6;
/** Channels named in the error of a bulk change; the rest are counted. */
const NAMED_FAILURES = 5;

const keyOf = (ch: Channel) => ch.uuid || ch.name;
// As in the channel header: a channel without a level doesn't notify.
const levelOf = (ch: Channel): NotifyLevel => ch.notifyLevel || 'none';
const levelFrom = (value: string) => LEVELS.find((l) => l.value === value)?.value;
const reasonOf = (err: unknown) => (err instanceof Error && err.message ? err.message : 'request failed');

function matchesLevel(ch: Channel, filter: LevelFilter): boolean {
  if (filter === 'any') return true;
  // Muting silences critical alerts too, so a muted channel is not a critical one.
  if (filter === 'critical') return Boolean(ch.notifyCritical) && levelOf(ch) !== 'none';
  return levelOf(ch) === filter;
}

/** By name, with sub-channels right after their parent. */
function compareChannels(a: Channel, b: Channel): number {
  return (
    compareNames(a.parentName ?? a.name, b.parentName ?? b.name) ||
    Number(Boolean(a.parentName)) - Number(Boolean(b.parentName)) ||
    compareNames(a.name, b.name)
  );
}

interface ChannelNotifySettingsProps {
  channels: Channel[];
  /** Saves one change and updates `channels`; rejects, with `channels` put back, when it was not saved. */
  onChange: (channel: Channel, change: NotifyChange) => Promise<void>;
}

/** The notification settings of every channel the caller is in: filter, change one, or change all that are listed. */
export function ChannelNotifySettings(props: ChannelNotifySettingsProps) {
  const [search, setSearch] = createSignal('');
  const [levelFilter, setLevelFilter] = createSignal<LevelFilter>('any');
  // The channels changed since the filters were last set. They stay listed at any level: a row that went away under
  // the pointer would move the ones below it.
  const [kept, setKept] = createSignal<ReadonlySet<string>>(new Set());
  const [limit, setLimit] = createSignal(PAGE);
  const [bulkLevel, setBulkLevel] = createSignal<NotifyLevel>('mentions');
  const [bulk, setBulk] = createSignal<{ done: number; total: number } | null>(null);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');

  const joined = createMemo(() => props.channels.filter((ch) => ch.member && !ch.archived).sort(compareChannels));
  const visible = createMemo(() => {
    const term = search().trim().toLowerCase().replace(/^#/, '');
    const filter = levelFilter();
    const keep = kept();
    return joined().filter(
      (ch) =>
        (matchesLevel(ch, filter) || keep.has(keyOf(ch))) &&
        (!term || channelMatches(ch, term) || Boolean(ch.team?.name.toLowerCase().includes(term))),
    );
  });
  const listed = createMemo(() => visible().slice(0, limit()));
  const bulkTargets = createMemo(() => visible().filter((ch) => levelOf(ch) !== bulkLevel()));

  /** The filters were set anew: list only what matches them, from the top. */
  function relist() {
    setKept(new Set<string>());
    setLimit(PAGE);
  }

  function clearMessages() {
    setError('');
    setStatus('');
  }

  async function changeOne(ch: Channel, change: NotifyChange, revert: () => void) {
    clearMessages();
    setKept((keys) => new Set(keys).add(keyOf(ch)));
    try {
      await props.onChange(ch, change);
    } catch (err) {
      // The control already shows the rejected choice; put the saved one back.
      flush();
      revert();
      setError(`Could not change #${ch.name}: ${reasonOf(err)}`);
    }
  }

  async function applyBulk() {
    const targets = bulkTargets();
    if (bulk() || targets.length === 0) return;
    const level = bulkLevel();
    const save = props.onChange;
    const failed: { name: string; reason: string }[] = [];
    let next = 0;
    let done = 0;
    clearMessages();
    setBulk({ done, total: targets.length });
    const worker = async () => {
      while (next < targets.length) {
        const ch = targets[next++]!;
        try {
          await save(ch, { level });
        } catch (err) {
          failed.push({ name: ch.name, reason: reasonOf(err) });
        }
        setBulk({ done: ++done, total: targets.length });
      }
    };
    await Promise.all(Array.from({ length: Math.min(BULK_CONCURRENCY, targets.length) }, worker));
    setBulk(null);

    const saved = targets.length - failed.length;
    if (saved > 0) {
      const label = LEVELS.find((l) => l.value === level)!.label;
      setStatus(`Set ${saved} ${saved === 1 ? 'channel' : 'channels'} to ${label}.`);
    }
    if (failed.length > 0) {
      const names = failed.slice(0, NAMED_FAILURES).map((f) => `#${f.name}`).join(', ');
      const more = failed.length > NAMED_FAILURES ? ` and ${failed.length - NAMED_FAILURES} more` : '';
      setError(`Could not change ${failed.length} of ${targets.length} channels (${names}${more}): ${failed[0]!.reason}`);
    }
  }

  return (
    <void-stack gap="inside">
      <h4 class="sf-settings__section-title">Channels</h4>
      <div class="sf-settings__desc">
        What each channel you are in notifies you about. Changes apply at once. Critical alerts are delivered at once,
        with their own sound; a muted channel is silent.
      </div>

      <div class="sf-settings__grid">
        <void-field label="Filter channels">
          <void-input
            size="sm"
            name="channel_notify_filter"
            placeholder="Channel or team name"
            value={search()}
            ref={voidEvents('void-input', {
              'void-input': (e) => {
                setSearch(e.detail.value);
                relist();
              },
            })}
          />
        </void-field>
        <void-field label="Current level">
          <void-select
            size="sm"
            aria-label="Current level"
            value={levelFilter()}
            ref={voidEvents('void-select', {
              'void-change': (e) => {
                const next = LEVEL_FILTERS.find((f) => f.value === e.detail.value);
                if (!next) return;
                setLevelFilter(next.value);
                relist();
              },
            })}
          >
            <select value={levelFilter()}>
              <For each={LEVEL_FILTERS}>{(f) => <option value={f.value}>{f.label}</option>}</For>
            </select>
          </void-select>
        </void-field>
      </div>

      <div class="sf-channel-notify__bulk">
        <span class="sf-channel-notify__count" role="status">
          {visible().length === joined().length
            ? `${joined().length} ${joined().length === 1 ? 'channel' : 'channels'}`
            : `${visible().length} of ${joined().length} channels`}
        </span>
        <div class="sf-channel-notify__bulk-controls">
          <span class="sf-channel-notify__bulk-label">Set listed to</span>
          <void-select
            size="sm"
            aria-label="Level for all listed channels"
            value={bulkLevel()}
            ref={voidEvents('void-select', {
              'void-change': (e) => {
                const next = levelFrom(e.detail.value);
                if (next) setBulkLevel(next);
              },
            })}
          >
            <select value={bulkLevel()} disabled={Boolean(bulk())}>
              <For each={LEVELS}>{(l) => <option value={l.value}>{l.label}</option>}</For>
            </select>
          </void-select>
          <void-button
            class="sf-channel-notify__apply"
            size="sm"
            variant="outline"
            disabled={Boolean(bulk()) || bulkTargets().length === 0 || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void applyBulk() })}
          >
            {bulk() ? `Saving ${bulk()!.done} of ${bulk()!.total}…` : `Change ${bulkTargets().length}`}
          </void-button>
        </div>
      </div>

      <Show
        when={visible().length > 0}
        fallback={
          <div class="sf-muted">
            {joined().length === 0 ? 'You are not in any channels.' : 'No channels match the filters.'}
          </div>
        }
      >
        <div class="sf-channel-notify__list" role="list" aria-label="Channel notification levels">
          {/* Keyed by channel, so that a saved change keeps its row and the keyboard focus in it. */}
          <For each={listed()} keyed={keyOf}>
            {(ch) => {
              let group: (HTMLElement & { value: string }) | undefined;
              let toggle: (HTMLElement & { checked: boolean }) | undefined;
              const muted = () => levelOf(ch()) === 'none';
              const changeLevel = (value: string) => {
                const level = levelFrom(value);
                if (!level || level === levelOf(ch())) return;
                void changeOne(ch(), { level }, () => {
                  if (group) group.value = levelOf(ch());
                });
              };
              const changeCritical = (critical: boolean) =>
                void changeOne(ch(), { critical }, () => {
                  if (toggle) toggle.checked = Boolean(ch().notifyCritical);
                });
              return (
                <div class="sf-channel-notify__row" role="listitem" data-channel={ch().name}>
                  <div class="sf-channel-notify__name">
                    <span class="sf-channel-notify__channel">#{ch().name}</span>
                    <Show when={ch().displayName && ch().displayName !== ch().name}>
                      <span class="sf-muted">{ch().displayName}</span>
                    </Show>
                    <Show when={ch().parentName}>
                      <span class="sf-muted">in #{ch().parentName}</span>
                    </Show>
                    <Show when={ch().team}>
                      <void-badge size="sm" variant="outline">{ch().team!.name}</void-badge>
                    </Show>
                  </div>
                  <void-segmented-control
                    size="sm"
                    aria-label={`Notification level for #${ch().name}`}
                    value={levelOf(ch())}
                    disabled={Boolean(bulk()) || undefined}
                    ref={[
                      (el: HTMLElement & { value: string }) => (group = el),
                      voidEvents('void-segmented-control', { 'void-change': (e) => changeLevel(e.detail.value) }),
                    ]}
                  >
                    <For each={LEVELS}>
                      {(l) => <void-segmented-control-item value={l.value}>{l.short}</void-segmented-control-item>}
                    </For>
                  </void-segmented-control>
                  <void-switch
                    size="sm"
                    aria-label={`Critical alerts for #${ch().name}`}
                    checked={ch().notifyCritical || undefined}
                    disabled={muted() || Boolean(bulk()) || undefined}
                    ref={[
                      (el: HTMLElement & { checked: boolean }) => (toggle = el),
                      voidEvents('void-switch', { 'void-change': (e) => changeCritical(e.detail.checked) }),
                    ]}
                  >
                    Critical
                  </void-switch>
                </div>
              );
            }}
          </For>
          <Show when={visible().length > limit()}>
            <void-button
              size="sm"
              variant="ghost"
              ref={voidEvents('void-button', { 'void-click': () => setLimit((n) => n + PAGE) })}
            >
              {`Show ${Math.min(PAGE, visible().length - limit())} more`}
            </void-button>
          </Show>
        </div>
      </Show>

      <Show when={error() || status()}>
        <div class="sf-channel-notify__messages">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <Show when={status()}>
            <void-alert color="success">
              <void-alert-description>{status()}</void-alert-description>
            </void-alert>
          </Show>
        </div>
      </Show>
    </void-stack>
  );
}
