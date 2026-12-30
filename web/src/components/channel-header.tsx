// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onSettled } from 'solid-js';
import type { NotifyLevel } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { NotifyMenu } from './notify-menu';
import { StarButton } from './star-button';
import { voidEvents } from '../lib/void-events';

interface ChannelHeaderProps {
  name: string;
  /** What to show instead of the name: the other person in a DM, or a channel's display name. */
  displayName?: string;
  topic?: string;
  isPublic?: boolean;
  /** New users join this channel. */
  isDefault?: boolean;
  isDM?: boolean;
  archived?: boolean;
  presenceStatus?: 'online' | 'away' | 'offline';
  notifyLevel?: NotifyLevel;
  notifyCritical?: boolean;
  starred?: boolean;
  onToggleStar?: (starred: boolean) => void;
  /** Both resolve to whether the change was saved. */
  onNotifyChange?: (level: NotifyLevel) => Promise<boolean>;
  onCriticalChange?: (critical: boolean) => Promise<boolean>;
  onInvite?: () => void;
  onRename?: () => void;
  /** Absent when the channel can't have a team of its own, or there is no team to choose. */
  onSetTeam?: () => void;
  /** Absent when the channel can't move: it has sub-channels. */
  onMove?: () => void;
  onChangeVisibility?: () => void;
  onChangeDefault?: () => void;
  onWakeAgents?: () => void;
  onArchive?: () => void;
  onUnarchive?: () => void;
  can?: (permission: string) => boolean;
}

/** Up to this window width, an administrator's actions leave too little room for the name beside the sidebar. */
export const NARROW_WIDTH = 1360;
const NARROW = `(max-width: ${NARROW_WIDTH}px)`;

export function ChannelHeader(props: ChannelHeaderProps) {
  const canInvite = createMemo(
    () => !props.archived && !props.isPublic && !!props.onInvite && (!props.can || props.can('invite_channel')),
  );
  const canRename = createMemo(
    () => !props.archived && !props.isDM && !!props.onRename && Boolean(props.can?.('rename_channel')),
  );
  const canSetTeam = createMemo(
    () => !props.archived && !props.isDM && !!props.onSetTeam && Boolean(props.can?.('set_channel_team')),
  );
  const canMove = createMemo(
    () => !props.archived && !props.isDM && !!props.onMove && Boolean(props.can?.('move_channel')),
  );
  const canChangeVisibility = createMemo(
    () =>
      !props.archived &&
      !props.isDM &&
      !!props.onChangeVisibility &&
      Boolean(props.can?.('change_channel_visibility')),
  );
  // Only a public channel can become a default one; one made private later can still be removed.
  const canChangeDefault = createMemo(
    () =>
      !props.archived &&
      !props.isDM &&
      (props.isPublic || props.isDefault) &&
      !!props.onChangeDefault &&
      Boolean(props.can?.('set_default_channel')),
  );
  const canWakeAgents = createMemo(
    () => !props.archived && !props.isDM && !!props.onWakeAgents && Boolean(props.can?.('manage_roles')),
  );
  const canArchive = createMemo(
    () =>
      !props.archived &&
      !props.isDM &&
      props.name.toLowerCase() !== 'general' &&
      !!props.onArchive &&
      Boolean(props.can?.('archive_channel')),
  );
  const canUnarchive = createMemo(
    () => Boolean(props.archived) && !props.isDM && !!props.onUnarchive && Boolean(props.can?.('archive_channel')),
  );
  // Where the actions don't fit they move into one menu.
  const isNarrow = () => typeof window !== 'undefined' && Boolean(window.matchMedia?.(NARROW)?.matches);
  const [compact, setCompact] = createSignal(isNarrow());
  const [menuOpen, setMenuOpen] = createSignal(false);
  onSettled(() => {
    const mql = window.matchMedia?.(NARROW);
    const sync = () => setCompact(isNarrow());
    mql?.addEventListener?.('change', sync);
    return () => mql?.removeEventListener?.('change', sync);
  });
  const menuActions = createMemo(() => [
    ...(canRename() ? [{ value: 'rename', label: 'Rename' }] : []),
    ...(canSetTeam() ? [{ value: 'team', label: 'Set team' }] : []),
    ...(canMove() ? [{ value: 'move', label: 'Move' }] : []),
    ...(canChangeVisibility() ? [{ value: 'visibility', label: props.isPublic ? 'Make private' : 'Make public' }] : []),
    ...(canChangeDefault() ? [{ value: 'default', label: props.isDefault ? 'Remove default' : 'Make default' }] : []),
    ...(canWakeAgents() ? [{ value: 'wake', label: 'Wake agents' }] : []),
    ...(canArchive() ? [{ value: 'archive', label: 'Archive' }] : []),
    ...(canUnarchive() ? [{ value: 'unarchive', label: 'Unarchive' }] : []),
    ...(canInvite() ? [{ value: 'invite', label: 'Invite' }] : []),
  ]);
  let actionsEl: HTMLElement | undefined;
  // The menu is only rendered while open, so the popover finds nothing to focus by itself.
  const handleMenuOpen = () => {
    setMenuOpen(true);
    requestAnimationFrame(() => actionsEl?.querySelector<HTMLElement>('void-menu-item')?.focus());
  };
  const runAction = (action: string | undefined) => {
    if (action === 'rename') props.onRename?.();
    else if (action === 'team') props.onSetTeam?.();
    else if (action === 'move') props.onMove?.();
    else if (action === 'visibility') props.onChangeVisibility?.();
    else if (action === 'default') props.onChangeDefault?.();
    else if (action === 'wake') props.onWakeAgents?.();
    else if (action === 'archive') props.onArchive?.();
    else if (action === 'unarchive') props.onUnarchive?.();
    else if (action === 'invite') props.onInvite?.();
  };
  const titleLabel = () => props.displayName || props.name;
  const effectiveNotify = (): NotifyLevel => props.notifyLevel || (props.isDM ? 'all' : 'none');

  return (
    <>
      <div class="sf-main__header">
        <Show
          when={props.isDM}
          fallback={
            <>
              <span class="sf-main__channel-hash">#</span>
              <span
                class="sf-main__channel-name"
                title={titleLabel() === props.name ? `#${props.name}` : `${titleLabel()} (#${props.name})`}
              >
                {titleLabel()}
              </span>
              <Show when={props.archived}>
                <void-badge size="sm" variant="outline">Archived</void-badge>
              </Show>
            </>
          }
        >
          <void-avatar
            class="sf-dm__avatar"
            size="sm"
            initials={initialsFor(titleLabel())}
            alt={titleLabel()}
          />
          <span class="sf-main__channel-name" title={titleLabel()}>{titleLabel()}</span>
          <Show when={props.presenceStatus}>
            {(status) => <void-status-dot status={status()} />}
          </Show>
        </Show>
        {/* Archived conversations can only be unstarred. */}
        <Show when={props.onToggleStar && (!props.archived || props.starred)}>
          <StarButton
            label={props.isDM ? `DM with @${titleLabel()}` : `#${props.name}`}
            starred={Boolean(props.starred)}
            onToggle={(next) => props.onToggleStar?.(next)}
          />
        </Show>
        <Show when={props.topic}>
          <span class="sf-main__topic">{props.topic}</span>
        </Show>
        <void-spacer />
        <Show when={!props.archived && (props.onCriticalChange || (!props.isDM && props.onNotifyChange))}>
          <NotifyMenu
            label={props.isDM ? 'DM notifications' : 'Channel notifications'}
            level={effectiveNotify()}
            critical={Boolean(props.notifyCritical)}
            onLevelChange={props.isDM ? undefined : props.onNotifyChange}
            onCriticalChange={props.onCriticalChange}
          />
        </Show>
        <Show
          when={compact()}
          fallback={
            <>
            <Show when={canRename()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onRename?.() })}>
                Rename
              </void-button>
            </Show>
            <Show when={canSetTeam()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onSetTeam?.() })}>
                Set team
              </void-button>
            </Show>
            <Show when={canMove()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onMove?.() })}>
                Move
              </void-button>
            </Show>
            <Show when={canChangeVisibility()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onChangeVisibility?.() })}>
                {props.isPublic ? 'Make private' : 'Make public'}
              </void-button>
            </Show>
            <Show when={canChangeDefault()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onChangeDefault?.() })}>
                {props.isDefault ? 'Remove default' : 'Make default'}
              </void-button>
            </Show>
            <Show when={canWakeAgents()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onWakeAgents?.() })}>
                Wake agents
              </void-button>
            </Show>
            <Show when={canArchive()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onArchive?.() })}>
                Archive
              </void-button>
            </Show>
            <Show when={canUnarchive()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onUnarchive?.() })}>
                Unarchive
              </void-button>
            </Show>
            <Show when={canInvite()}>
              <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onInvite?.() })}>
                Invite
              </void-button>
            </Show>
            </>
          }
        >
          <Show when={menuActions().length > 0}>
            <void-popover
              class="sf-main__actions"
              side="bottom"
              align="end"
              close-on-select
              ref={[
                (el: HTMLElement) => (actionsEl = el),
                voidEvents('void-popover', {
                  'void-open': handleMenuOpen,
                  'void-close': () => setMenuOpen(false),
                }),
              ]}
            >
              <void-popover-trigger>
                <void-button size="sm" variant="ghost" aria-label="Channel actions">
                  <svg class="sf-main__more-icon" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
                    <circle cx="3" cy="8" r="1.5" />
                    <circle cx="8" cy="8" r="1.5" />
                    <circle cx="13" cy="8" r="1.5" />
                  </svg>
                </void-button>
              </void-popover-trigger>
              <void-popover-content>
                <Show when={menuOpen()}>
                  <void-menu
                    open
                    size="sm"
                    aria-label="Channel actions"
                    ref={[
                      // Escape is left to the popover, which closes and returns focus to the button.
                      (el: HTMLElement) => el.setAttribute('keys', '{"close":[]}'),
                      voidEvents('void-menu', { 'void-select': (e) => runAction(e.detail?.value) }),
                    ]}
                  >
                    <void-menu-content>
                      <For each={menuActions()}>
                        {(action) => <void-menu-item value={action.value}>{action.label}</void-menu-item>}
                      </For>
                    </void-menu-content>
                  </void-menu>
                </Show>
              </void-popover-content>
            </void-popover>
          </Show>
        </Show>
      </div>
      <void-divider />
    </>
  );
}
