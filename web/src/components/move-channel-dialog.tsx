// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel } from '@workfort/sharkfin-client';
import { parentChoices } from '../lib/channel-move';
import { channelLabelWithName, channelMatches } from '../lib/channel-tree';
import { errorText } from '../lib/error-text';
import { voidEvents } from '../lib/void-events';

/** Rows listed at once; the filter finds the others. */
const MAX_ROWS = 50;

interface MoveChannelDialogProps {
  open: boolean;
  channel?: Channel;
  channels: Channel[];
  /** Whether the person may move the channel to a parent of another team. */
  canChangeTeam: boolean;
  /** Gets the new parent (UUID or name), or "" for the top level. */
  onMove: (parent: string) => Promise<void> | void;
  onClose: () => void;
}

const refOf = (ch: Channel) => ch.uuid || ch.name;

export function MoveChannelDialog(props: MoveChannelDialogProps) {
  const [query, setQuery] = createSignal('');
  /** The chosen parent, "" for the top level, or null before a choice. */
  const [target, setTarget] = createSignal<string | null>(null);
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  // Start afresh each time the dialog opens (or the channel changes while open).
  createEffect(
    () => (props.open ? props.channel?.name : undefined),
    (channel) => {
      if (channel === undefined) return;
      setQuery('');
      setTarget(null);
      setError('');
      setSaving(false);
    },
  );

  const choices = createMemo(() =>
    props.open && props.channel ? parentChoices(props.channel, props.channels, props.canChangeTeam) : [],
  );
  const matches = createMemo(() => {
    const term = query().trim().replace(/^#/, '').toLowerCase();
    return term
      ? choices().filter((c) => channelMatches(c, term) || Boolean(c.team?.name.toLowerCase().includes(term)))
      : choices();
  });
  const shown = createMemo(() => matches().slice(0, MAX_ROWS));
  const parent = createMemo(() => choices().find((c) => refOf(c) === target()));
  const canMove = () => !saving() && (target() === '' || Boolean(parent()));

  /** What else the move changes. */
  const effects = createMemo(() => {
    const ch = props.channel;
    const to = parent();
    if (!ch || !to) return '';
    const notes: string[] = [];
    if (to.team?.id !== ch.team?.id) {
      notes.push(to.team ? `It joins the team ${to.team.name}.` : 'It leaves its team.');
    }
    if (!ch.parentName && ch.displayName) notes.push(`Its display name "${ch.displayName}" is removed.`);
    return notes.join(' ');
  });

  async function handleMove() {
    const to = target();
    if (!canMove() || to === null) return;
    setSaving(true);
    setError('');
    try {
      await props.onMove(to);
    } catch (err) {
      setError(errorText(err, 'Failed to move the channel.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog
      size="sm"
      class="sf-move-dialog"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>Move #{props.channel?.name}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <div class="sf-dialog__hint">
            {props.channel?.parentName ? `Now under #${props.channel.parentName}. ` : ''}
            Choose the parent channel. The channel keeps its name, members and messages.
          </div>
          <void-input
            type="search"
            size="sm"
            placeholder="Filter by channel or team…"
            aria-label="Filter parent channels"
            value={query()}
            ref={voidEvents('void-input', { 'void-input': (e) => setQuery(e.detail.value) })}
          />
          <void-list class="sf-parent-list" aria-label="Parent channel">
            <Show when={props.channel?.parentName}>
              <void-list-item
                interactive
                data-parent=""
                selected={target() === '' || undefined}
                aria-current={target() === '' ? 'true' : undefined}
                ref={voidEvents('void-list-item', { 'void-click': () => setTarget('') })}
              >
                <span class="sf-picker__name">Top level (no parent)</span>
              </void-list-item>
            </Show>
            <For each={shown()}>
              {(ch) => (
                <void-list-item
                  interactive
                  data-parent={ch.name}
                  selected={target() === refOf(ch) || undefined}
                  aria-current={target() === refOf(ch) ? 'true' : undefined}
                  ref={voidEvents('void-list-item', { 'void-click': () => setTarget(refOf(ch)) })}
                >
                  <span class="sf-picker__name">{channelLabelWithName(ch)}</span>
                  <Show when={ch.team}>{(team) => <span class="sf-dialog__hint">{team().name}</span>}</Show>
                </void-list-item>
              )}
            </For>
          </void-list>
          <Show when={matches().length === 0}>
            <div class="sf-dialog__hint">
              {choices().length === 0 ? 'No channel can be its parent.' : 'No matching channels.'}
            </div>
          </Show>
          <Show when={matches().length > shown().length}>
            <div class="sf-dialog__hint">
              {matches().length - shown().length} more channels. Type to filter.
            </div>
          </Show>
          <Show when={effects()}>
            <div class="sf-dialog__hint" role="status">{effects()}</div>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button
          variant="ghost"
          disabled={saving() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}
        >
          Cancel
        </void-button>
        <void-button
          variant="filled"
          disabled={!canMove() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void handleMove() })}
        >
          {saving() ? 'Moving…' : 'Move'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
