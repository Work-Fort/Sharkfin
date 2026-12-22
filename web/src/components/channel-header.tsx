// SPDX-License-Identifier: Apache-2.0
import { Show, createMemo } from 'solid-js';
import type { NotifyLevel } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { StarButton } from './star-button';
import { voidEvents } from '../lib/void-events';

const VALID_NOTIFY_LEVELS = new Set<string>(['all', 'mentions', 'none']);

interface ChannelHeaderProps {
  name: string;
  displayName?: string;
  topic?: string;
  isPublic?: boolean;
  isDM?: boolean;
  archived?: boolean;
  presenceStatus?: 'online' | 'away' | 'offline';
  notifyLevel?: NotifyLevel;
  notifySaving?: boolean;
  starred?: boolean;
  onToggleStar?: (starred: boolean) => void;
  onNotifyChange?: (level: NotifyLevel) => void;
  onInvite?: () => void;
  onRename?: () => void;
  onChangeVisibility?: () => void;
  onArchive?: () => void;
  onUnarchive?: () => void;
  can?: (permission: string) => boolean;
}

export function ChannelHeader(props: ChannelHeaderProps) {
  const canInvite = createMemo(
    () => !props.archived && !props.isPublic && !!props.onInvite && (!props.can || props.can('invite_channel')),
  );
  const canRename = createMemo(
    () => !props.archived && !props.isDM && !!props.onRename && Boolean(props.can?.('rename_channel')),
  );
  const canChangeVisibility = createMemo(
    () =>
      !props.archived &&
      !props.isDM &&
      !!props.onChangeVisibility &&
      Boolean(props.can?.('change_channel_visibility')),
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
  const titleLabel = () => props.displayName || props.name;
  const effectiveNotify = (): NotifyLevel => props.notifyLevel || 'none';

  return (
    <>
      <div class="sf-main__header">
        <Show
          when={props.isDM}
          fallback={
            <>
              <span class="sf-main__channel-hash">#</span>
              <span class="sf-main__channel-name">{titleLabel()}</span>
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
          <span class="sf-main__channel-name">{titleLabel()}</span>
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
        <Show when={!props.isDM && !props.archived && props.onNotifyChange}>
          <void-select
            size="sm"
            class="sf-main__notify"
            aria-label="Channel notifications"
            value={effectiveNotify()}
            ref={voidEvents('void-select', {
              'void-change': (e) => {
                const next = e.detail.value as NotifyLevel;
                if (VALID_NOTIFY_LEVELS.has(next)) {
                  props.onNotifyChange?.(next);
                }
              },
            })}
          >
            <select disabled={props.notifySaving || undefined} value={effectiveNotify()}>
              <option value="all">All messages</option>
              <option value="mentions">Mentions only</option>
              <option value="none">Muted</option>
            </select>
          </void-select>
        </Show>
        <Show when={canRename()}>
          <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onRename?.() })}>
            Rename
          </void-button>
        </Show>
        <Show when={canChangeVisibility()}>
          <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onChangeVisibility?.() })}>
            {props.isPublic ? 'Make private' : 'Make public'}
          </void-button>
        </Show>
        <Show when={canArchive()}>
          <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onArchive?.() })}>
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
      </div>
      <void-divider />
    </>
  );
}
