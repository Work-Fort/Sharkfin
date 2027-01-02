// SPDX-License-Identifier: Apache-2.0
// The signed-in person at the top of the sidebar: their picture, name and menu, and the dialogs the menu opens.
import { Show, createMemo, onSettled, type Accessor } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { SharkfinClient, User } from '@workfort/sharkfin-client';
import type { CustomMediaStore } from '../stores/custom-media';
import { iconOnly } from '../lib/button-state';
import { userPresenceStatus } from '../lib/dm';
import { hostMuted, watchAppMuted, watchHostNotificationsMuted } from '../lib/sound';
import { voidEvents } from '../lib/void-events';
import { ProfilePictureDialog } from './profile-picture-dialog';
import { PersonAvatar, personName } from './sender-avatar';
import { HOST_MUTED_LABEL } from './sound-toggle';
import { StatusDialog } from './status-dialog';
import { StatusEmoji } from './status-emoji';

const icon = (children: JSX.Element): JSX.Element => (
  <svg class="sf-profile__icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    {children}
  </svg>
);

export interface ProfileMenuProps {
  username: string;
  /** Shown until the list of users says another. */
  displayName?: string;
  user?: User;
  soundEnabled?: boolean;
  hasUnread: boolean;
  onSetStatus?: () => void;
  onProfilePicture?: () => void;
  onToggleSound?: () => void;
  onMarkAllRead?: () => void;
  onOpenSettings?: () => void;
}

export function ProfileMenu(props: ProfileMenuProps) {
  onSettled(() => watchHostNotificationsMuted());
  onSettled(() => watchAppMuted());
  const user = () => props.user ?? ({ username: props.username, displayName: props.displayName, online: true, type: 'user' } satisfies User);
  const name = () => personName(props.username, user());
  const muteLabel = () => {
    if (hostMuted()) return HOST_MUTED_LABEL;
    return (props.soundEnabled ?? true) ? 'Mute notifications' : 'Unmute notifications';
  };
  const run = (action: string) => {
    if (action === 'status') props.onSetStatus?.();
    else if (action === 'picture') props.onProfilePicture?.();
    else if (action === 'mute') props.onToggleSound?.();
    else if (action === 'read') props.onMarkAllRead?.();
    else if (action === 'settings') props.onOpenSettings?.();
  };

  return (
    <div class="sf-sidebar__head sf-profile">
      <PersonAvatar class="sf-profile__avatar" size="sm" username={props.username} user={user()} status={userPresenceStatus(user())} />
      <span class="sf-profile__name" title={name()}>{name()}</span>
      <StatusEmoji status={props.user?.status} />
      <void-dropdown-menu
        class="sf-profile__menu"
        align="start"
        ref={voidEvents('void-dropdown-menu', { 'void-select': (e) => run(e.detail.value) })}
      >
        <void-dropdown-menu-trigger>
          <void-button size="sm" variant="ghost" ref={iconOnly} aria-label="Your menu" title="Your menu">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <circle cx="3" cy="8" r="1.5" />
              <circle cx="8" cy="8" r="1.5" />
              <circle cx="13" cy="8" r="1.5" />
            </svg>
          </void-button>
        </void-dropdown-menu-trigger>
        <void-dropdown-menu-content>
          <Show when={props.onSetStatus}>
            <void-dropdown-menu-item value="status">
              {icon(<><circle cx="12" cy="12" r="9" /><path d="M8.5 14.5a4.5 4.5 0 0 0 7 0M9 9.5v.01M15 9.5v.01" /></>)}
              Set a status
            </void-dropdown-menu-item>
          </Show>
          <Show when={props.onProfilePicture}>
            <void-dropdown-menu-item value="picture">
              {icon(<><path d="M9.5 5h5l1.75 2.5H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.75z" /><circle cx="12" cy="13" r="3.25" /></>)}
              Profile picture
            </void-dropdown-menu-item>
          </Show>
          <Show when={(props.onSetStatus || props.onProfilePicture) && (props.onToggleSound || props.onMarkAllRead)}>
            <void-dropdown-menu-separator />
          </Show>
          <Show when={props.onToggleSound}>
            <void-dropdown-menu-item value="mute" disabled={hostMuted() || undefined}>
              {icon(<><path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" /><path d="M13.73 21a2 2 0 0 1-3.46 0" /></>)}
              {muteLabel()}
            </void-dropdown-menu-item>
          </Show>
          <Show when={props.onMarkAllRead}>
            <void-dropdown-menu-item value="read" disabled={!props.hasUnread || undefined} aria-keyshortcuts="Shift+Escape">
              {icon(<><path d="M2 12.5l4.5 4.5L17 6.5" /><path d="M12 16l1 1L23.5 6.5" /></>)}
              Mark all as read
              <span class="sf-profile__keys" aria-hidden="true">Shift+Esc</span>
            </void-dropdown-menu-item>
          </Show>
          <Show when={props.onOpenSettings}>
            <void-dropdown-menu-separator />
            <void-dropdown-menu-item value="settings">
              {icon(<><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" /></>)}
              Settings
            </void-dropdown-menu-item>
          </Show>
        </void-dropdown-menu-content>
      </void-dropdown-menu>
    </div>
  );
}

export type ProfileDialog = 'status' | 'picture' | null;

interface ProfileDialogsProps {
  open: ProfileDialog;
  client: SharkfinClient;
  users: { users: () => User[]; setUsers: (next: (prev: User[]) => User[]) => unknown };
  username: string;
  displayName?: string;
  customMedia?: CustomMediaStore;
  onClose: () => void;
}

/** Each is mounted when it is first opened, and then stays, to close as usual. */
export function ProfileDialogs(props: ProfileDialogsProps) {
  const once = (name: ProfileDialog): Accessor<boolean> => createMemo<boolean>((was) => Boolean(was || props.open === name));
  const statusMounted = once('status');
  const pictureMounted = once('picture');
  const user = () =>
    props.users.users().find((u) => u.username === props.username) ??
    ({ username: props.username, displayName: props.displayName, online: true, type: 'user' } satisfies User);
  /** Shown at once, before the event that tells everyone. */
  const patch = (change: Partial<User>) =>
    props.users.setUsers((prev) => prev.map((u) => (u.username === props.username ? { ...u, ...change } : u)));

  return (
    <>
      <Show when={statusMounted()}>
        <StatusDialog
          open={props.open === 'status'}
          client={props.client}
          customMedia={props.customMedia}
          onSaved={(mine) => patch({ status: mine.status })}
          onClose={props.onClose}
        />
      </Show>
      <Show when={pictureMounted()}>
        <ProfilePictureDialog
          open={props.open === 'picture'}
          client={props.client}
          username={props.username}
          user={user()}
          onSaved={({ avatarRef, avatarUrl }) => patch({ avatarRef, avatarUrl })}
          onClose={props.onClose}
        />
      </Show>
    </>
  );
}
