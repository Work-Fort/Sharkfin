// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, For, Show } from 'solid-js';
import type { Channel, DM, SearchHit, SearchMessagesOptions, SharkfinClient } from '@workfort/sharkfin-client';
import { channelLabel } from '../lib/channel-tree';
import { formatLocalizedTimestamp, formatTimestampForSpeech, formatTimestampTooltip } from '../lib/date';
import { dmPeerName } from '../lib/dm';
import { voidEvents } from '../lib/void-events';

interface SearchDialogProps {
  open: boolean;
  client: () => Pick<SharkfinClient, 'searchMessages'>;
  channels: Channel[];
  dms: DM[];
  currentUsername: string;
  onView: (hit: SearchHit) => void;
  onClose: () => void;
}

const hitId = (hit: SearchHit) => hit.message.id!;

/** What a local date and time field holds, as an instant. */
function instant(local: string): Date | undefined {
  const at = new Date(local);
  return local && !Number.isNaN(at.getTime()) ? at : undefined;
}

/** Finds messages by their words in every conversation the reader can open. What was found stays when it closes. */
export function SearchDialog(props: SearchDialogProps) {
  let inputEl: HTMLElement | undefined;
  const [query, setQuery] = createSignal('');
  const [channel, setChannel] = createSignal('');
  const [from, setFrom] = createSignal('');
  const [after, setAfter] = createSignal('');
  const [before, setBefore] = createSignal('');
  /** null before the first search. */
  const [hits, setHits] = createSignal<SearchHit[] | null>(null);
  const [cursor, setCursor] = createSignal('');
  const [loading, setLoading] = createSignal(false);
  const [failed, setFailed] = createSignal(false);

  // The search that is shown: older pages need the same words and filters, whatever the fields hold by then.
  let shown: { q: string; opts: SearchMessagesOptions } | undefined;
  // Bumped per search, so that the answer to an earlier one is dropped.
  let generation = 0;

  async function load(next?: string): Promise<void> {
    if (!shown) return;
    const run = ++generation;
    const { q, opts } = shown;
    setLoading(true);
    setFailed(false);
    if (!next) {
      setHits(null);
      setCursor('');
    }
    try {
      const page = await props.client().searchMessages(q, next ? { ...opts, cursor: next } : opts);
      if (run !== generation) return;
      setHits((prev) => [...((next && prev) || []), ...page.results]);
      setCursor(page.nextCursor ?? '');
    } catch {
      if (run === generation) setFailed(true);
    } finally {
      if (run === generation) setLoading(false);
    }
  }

  function search() {
    const q = query().trim();
    if (!q) return;
    shown = {
      q,
      opts: {
        channel: channel() || undefined,
        from: from().trim().replace(/^@/, '') || undefined,
        after: instant(after()),
        before: instant(before()),
      },
    };
    void load();
  }

  function onKeyDown(e: KeyboardEvent) {
    // An open list of channels takes Enter for itself.
    if (e.key !== 'Enter' || e.defaultPrevented || e.isComposing) return;
    if (!(e.target as Element | null)?.closest?.('void-input')) return;
    e.preventDefault();
    search();
  }

  const focusInput = () => inputEl?.focus?.();
  createEffect(
    () => props.open,
    (open) => {
      if (!open) return;
      const timer = setTimeout(focusInput, 50);
      return () => clearTimeout(timer);
    },
  );

  const place = (hit: SearchHit): string => {
    const dm = props.dms.find((d) => d.channel === hit.message.channel);
    return dm ? dmPeerName(dm, props.currentUsername) : `#${hit.channelDisplayName ?? hit.message.channel}`;
  };

  const textField = (label: string, value: () => string, set: (v: string) => void, type: 'text' | 'datetime-local') => (
    <void-field label={label}>
      <void-input
        type={type}
        size="sm"
        aria-label={label}
        value={value()}
        ref={voidEvents('void-input', { 'void-input': (e) => set(e.detail.value ?? '') })}
      />
    </void-field>
  );

  return (
    <void-dialog
      size="lg"
      class="sf-search"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', { 'void-open': focusInput, 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>Search messages</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside" onKeyDown={onKeyDown}>
          <div class="sf-search__query">
            <void-input
              type="search"
              size="sm"
              placeholder="Search messages"
              aria-label="Search messages"
              value={query()}
              ref={[
                (el) => {
                  inputEl = el;
                },
                voidEvents('void-input', { 'void-input': (e) => setQuery(e.detail.value ?? '') }),
              ]}
            />
            <void-button
              size="sm"
              variant="filled"
              disabled={!query().trim()}
              ref={voidEvents('void-button', { 'void-click': search })}
            >
              Search
            </void-button>
          </div>
          <div class="sf-search__filters">
            <void-field label="Channel">
              <void-combobox
                size="sm"
                aria-label="Channel"
                placeholder="All channels"
                value={channel()}
                ref={voidEvents('void-combobox', { 'void-change': (e) => setChannel(e.detail.value) })}
              >
                <void-combobox-content>
                  <Show when={props.open}>
                    <void-option value="">All channels</void-option>
                    <For each={props.channels}>{(ch) => <void-option value={ch.uuid ?? ch.name}>{`#${channelLabel(ch)}`}</void-option>}</For>
                    <For each={props.dms}>{(dm) => <void-option value={dm.channel}>{dmPeerName(dm, props.currentUsername)}</void-option>}</For>
                  </Show>
                </void-combobox-content>
              </void-combobox>
            </void-field>
            {textField('From', from, setFrom, 'text')}
            {textField('After', after, setAfter, 'datetime-local')}
            {textField('Before', before, setBefore, 'datetime-local')}
          </div>
          <Show when={(hits()?.length ?? 0) > 0}>
            <div class="sf-search__results" role="list" aria-label="Search messages">
              <For each={hits() ?? []} keyed={hitId}>
                {(hit) => (
                  <div class="sf-search__hit" role="listitem" data-message-id={hitId(hit())}>
                    <div class="sf-search__context">
                      <span class="sf-search__place">{place(hit())}</span>
                      <span class="sf-search__from">{hit().message.from}</span>
                      <time
                        class="sf-muted"
                        datetime={hit().message.sentAt}
                        title={formatTimestampTooltip(hit().message.sentAt)}
                        aria-label={formatTimestampForSpeech(hit().message.sentAt)}
                      >
                        {formatLocalizedTimestamp(hit().message.sentAt)}
                      </time>
                    </div>
                    <div class="sf-search__snippet">{hit().snippet}</div>
                    <void-button
                      class="sf-search__view"
                      size="sm"
                      variant="outline"
                      ref={voidEvents('void-button', {
                        'void-click': () => {
                          props.onView(hit());
                          props.onClose();
                        },
                      })}
                    >
                      View in channel
                    </void-button>
                  </div>
                )}
              </For>
            </div>
          </Show>
          <Show when={loading()}>
            <div class="sf-muted" role="status">Loading…</div>
          </Show>
          <Show when={failed()}>
            <div role="alert">Could not search messages.</div>
          </Show>
          <Show when={!loading() && !failed() && hits()?.length === 0}>
            <div class="sf-muted" role="status">No matching messages.</div>
          </Show>
          <Show when={cursor() && !loading()}>
            <void-button
              class="sf-search__more"
              size="sm"
              variant="outline"
              ref={voidEvents('void-button', { 'void-click': () => void load(cursor()) })}
            >
              Load older
            </void-button>
          </Show>
        </void-stack>
      </void-dialog-body>
    </void-dialog>
  );
}
