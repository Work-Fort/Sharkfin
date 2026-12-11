// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { getClient } from '../client';

export type NotifyLevel = 'all' | 'mentions' | 'none';

export interface AutoJoinEntry {
  channel: string;
  level: NotifyLevel;
}

const VALID_LEVELS = new Set<string>(['all', 'mentions', 'none']);

/** Parses server auto_join_channels string into structured entries. Defaults to general:all when unset. */
export function parseAutoJoinSetting(raw: string | undefined): AutoJoinEntry[] {
  if (raw === undefined) {
    return [{ channel: 'general', level: 'all' }];
  }
  const trimmed = raw.trim();
  if (trimmed === '') return [];

  const seen = new Set<string>();
  const out: AutoJoinEntry[] = [];
  for (const part of trimmed.split(',')) {
    const entry = part.trim();
    if (!entry) continue;
    const colonIdx = entry.indexOf(':');
    const channel = (colonIdx >= 0 ? entry.slice(0, colonIdx) : entry).trim().replace(/^#/, '');
    if (!channel || seen.has(channel)) continue;
    const rawLevel = colonIdx >= 0 ? entry.slice(colonIdx + 1).trim().toLowerCase() : 'all';
    const level: NotifyLevel = VALID_LEVELS.has(rawLevel) ? (rawLevel as NotifyLevel) : 'all';
    seen.add(channel);
    out.push({ channel, level });
  }
  return out;
}

/** Serializes structured auto-join entries into canonical "ch1:level1,ch2:level2" form. */
export function serializeAutoJoinSetting(entries: AutoJoinEntry[]): string {
  return entries.map((e) => `${e.channel}:${e.level}`).join(',');
}

interface SettingsDialogProps {
  open: boolean;
  channels: Channel[];
  onClose: () => void;
}

export function SettingsDialog(props: SettingsDialogProps) {
  const [entries, setEntries] = createSignal<AutoJoinEntry[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  const [newChannel, setNewChannel] = createSignal('');
  const [newLevel, setNewLevel] = createSignal<NotifyLevel>('all');

  const availableChannels = createMemo(() => {
    const selected = new Set(entries().map((e) => e.channel));
    return props.channels.filter((c) => c.public && !selected.has(c.name));
  });

  createEffect(() => {
    const avail = availableChannels();
    if (avail.length === 0) {
      setNewChannel('');
    } else if (!avail.some((c) => c.name === newChannel())) {
      setNewChannel(avail[0].name);
    }
  });

  createEffect(() => {
    if (!props.open) return;
    setError('');
    setLoading(true);
    setNewLevel('all');
    getClient()
      .getSettings()
      .then((settings) => {
        setEntries(parseAutoJoinSetting(settings['auto_join_channels']));
      })
      .catch(() => {
        setError('Failed to load server settings.');
      })
      .finally(() => setLoading(false));
  });

  function updateLevel(channel: string, level: NotifyLevel) {
    setEntries((prev) => prev.map((e) => (e.channel === channel ? { ...e, level } : e)));
  }

  function removeChannel(channel: string) {
    setEntries((prev) => prev.filter((e) => e.channel !== channel));
  }

  function addChannel() {
    const ch = newChannel().trim();
    if (!ch || entries().some((e) => e.channel === ch)) return;
    setEntries((prev) => [...prev, { channel: ch, level: newLevel() }]);
    setNewLevel('all');
  }

  async function handleSave() {
    if (saving()) return;
    setSaving(true);
    setError('');
    try {
      await getClient().setSetting('auto_join_channels', serializeAutoJoinSetting(entries()));
      props.onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save server settings.');
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog size="md" open={props.open || undefined} on:void-close={props.onClose}>
      <void-dialog-title>Server Settings</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <div class="sf-settings__desc">
            Public channels automatically joined (and their initial watch level) when a new user or agent connects.
          </div>

          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>

          <Show when={loading()}>
            <void-stack gap="tight">
              <void-skeleton shape="text" />
              <void-skeleton shape="text" />
            </void-stack>
          </Show>

          <Show when={!loading()}>
            <Show
              when={entries().length > 0}
              fallback={<div class="sf-muted">No auto-join channels configured.</div>}
            >
              <void-stack gap="tight">
                <For each={entries()}>
                  {(entry) => (
                    <div class="sf-settings__row">
                      <span class="sf-settings__channel">#{entry.channel}</span>
                      <void-select
                        size="sm"
                        aria-label={`Notification level for #${entry.channel}`}
                        value={entry.level}
                        on:void-change={(e: CustomEvent<{ value: string }>) => {
                          const v = e.detail.value as NotifyLevel;
                          if (VALID_LEVELS.has(v)) updateLevel(entry.channel, v);
                        }}
                      >
                        <select value={entry.level}>
                          <option value="all">All messages</option>
                          <option value="mentions">Mentions only</option>
                          <option value="none">Muted (none)</option>
                        </select>
                      </void-select>
                      <void-button
                        size="sm"
                        variant="ghost"
                        aria-label={`Remove #${entry.channel}`}
                        on:void-click={() => removeChannel(entry.channel)}
                      >
                        Remove
                      </void-button>
                    </div>
                  )}
                </For>
              </void-stack>
            </Show>

            <Show when={availableChannels().length > 0}>
              <div class="sf-settings__add">
                <void-select
                  size="sm"
                  aria-label="Channel to add"
                  value={newChannel()}
                  on:void-change={(e: CustomEvent<{ value: string }>) => setNewChannel(e.detail.value)}
                >
                  <select value={newChannel()}>
                    <For each={availableChannels()}>
                      {(ch) => <option value={ch.name}>#{ch.name}</option>}
                    </For>
                  </select>
                </void-select>
                <void-select
                  size="sm"
                  aria-label="Initial watch level"
                  value={newLevel()}
                  on:void-change={(e: CustomEvent<{ value: string }>) => {
                    const v = e.detail.value as NotifyLevel;
                    if (VALID_LEVELS.has(v)) setNewLevel(v);
                  }}
                >
                  <select value={newLevel()}>
                    <option value="all">All messages</option>
                    <option value="mentions">Mentions only</option>
                    <option value="none">Muted (none)</option>
                  </select>
                </void-select>
                <void-button size="sm" variant="outline" on:void-click={addChannel}>
                  Add
                </void-button>
              </div>
            </Show>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" on:void-click={props.onClose}>Cancel</void-button>
        <void-button variant="filled" disabled={loading() || saving() || undefined} on:void-click={() => void handleSave()}>
          {saving() ? 'Saving…' : 'Save'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
