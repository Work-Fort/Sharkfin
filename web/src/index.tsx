// SPDX-License-Identifier: Apache-2.0
import { render } from '@solidjs/web';
import { SharkfinChat } from './components/chat';
import { ChannelSidebar } from './components/sidebar';
import { CreateChannelDialog } from './components/create-channel-dialog';
import { DMDialog } from './components/dm-dialog';
import { SettingsDialog } from './components/settings-dialog';
import { connectionState, getStores, loading, setCurrentUsername } from './stores';
import type { Channel, UnreadCount } from '@workfort/sharkfin-client';
import { getClient } from './client';
import { Show, createEffect, createSignal, onSettled } from 'solid-js';
import { ensureSessionIdentity, sessionUsername } from './lib/session-identity';
import { isAndroidShell, soundEnabled, toggleSound } from './lib/sound';
import { syncMfeBusyAttribute } from './lib/rollout';
import { acquireSoundListener } from './lib/sound-listener';

/**
 * The signed-in username in module-federation mode, from Sharkfin's own session
 * (`/api/v1/auth/session`). Empty until that resolves.
 */
function useMfUsername() {
  onSettled(() => {
    void ensureSessionIdentity();
  });
  // Opened without a network, the first try failed: queued messages wait for the name.
  createEffect(connectionState, (state) => {
    if (state === 'connected') void ensureSessionIdentity();
  });
  return sessionUsername;
}

/**
 * Holds the shared notification-sound listener for the lifetime of an MFE
 * root, so chimes keep playing while either the chat or the sidebar is
 * mounted (and play once when both are).
 */
function useSoundListener() {
  onSettled(() => acquireSoundListener());
}

/** Keeps the store's username in step with the MFE session username. */
function useSyncStoreUsername(username: () => string) {
  createEffect(username, (name) => {
    // Unconditional: a fort switch resets the session username to '', which
    // must clear the store's copy rather than keep the previous fort's user.
    setCurrentUsername(name);
  });
}

function SharkfinApp(props: { connected: boolean; route?: string }) {
  const username = useMfUsername();
  useSyncStoreUsername(username);
  useSoundListener();
  return <SharkfinChat connected={props.connected} route={props.route} username={username() || undefined} />;
}

const roots = new WeakMap<HTMLElement, () => void>();

export function mount(el: HTMLElement, props: { connected: boolean; route?: string }) {
  const disposeRender = render(() => <SharkfinApp connected={props.connected} route={props.route} />, el);
  const stopBusySync = syncMfeBusyAttribute(el);
  roots.set(el, () => {
    stopBusySync();
    disposeRender();
  });
}

export function unmount(el: HTMLElement) {
  const dispose = roots.get(el);
  if (dispose) {
    dispose();
    roots.delete(el);
  }
}

export const manifest = {
  name: 'sharkfin',
  label: 'Chat',
  route: '/chat',
  display: 'nav' as const,
};

function SidebarContent() {
  useSoundListener();
  return (
    <Show
      when={!loading()}
      fallback={
        <div class="sf-loading">
          <void-stack gap="tight">
            <void-skeleton shape="text" />
            <void-skeleton shape="text" />
            <void-skeleton shape="text" />
          </void-stack>
        </div>
      }
    >
      <SidebarLoaded />
    </Show>
  );
}

export function mountSidebar(el: HTMLElement) {
  const dispose = render(() => <SidebarContent />, el);
  roots.set(el, dispose);
}

export function unmountSidebar(el: HTMLElement) {
  const dispose = roots.get(el);
  if (dispose) {
    dispose();
    roots.delete(el);
  }
}

function SidebarLoaded() {
  const { channels, users, unread, permissions } = getStores();
  const canHistory = () => permissions.can('history');
  const username = useMfUsername();
  useSyncStoreUsername(username);
  const [dmDialogOpen, setDmDialogOpen] = createSignal(false);
  const [createChannelOpen, setCreateChannelOpen] = createSignal(false);
  const [createChannelParent, setCreateChannelParent] = createSignal<Channel | null>(null);
  const [settingsOpen, setSettingsOpen] = createSignal(false);

  async function handleDMSelect(username: string) {
    setDmDialogOpen(false);
    const result = await getClient().dmOpen(username);
    channels.setActiveChannel(result.channel);
    getClient().dmList().then((dms) => channels.setDms?.(dms)).catch(() => {});
  }

  async function handleCreateChannel(name: string, isPublic: boolean, parent?: string) {
    setCreateChannelOpen(false);
    setCreateChannelParent(null);
    const created = await getClient().createChannel(name, isPublic, parent ? { parent } : undefined);
    getClient().channels().then((chs) => channels.setChannels?.(chs)).catch(() => {});
    channels.setActiveChannel(created?.name || name);
  }

  async function handleJoinChannel(channel: string) {
    try {
      await getClient().joinChannel(channel);
      const chs = await getClient().channels();
      channels.setChannels?.(chs);
      channels.setActiveChannel(channel);
    } catch {
      // Non-fatal — user can still preview public channels and join from the banner.
    }
  }

  return (
    <>
      <ChannelSidebar
        channels={channels.channels()}
        myTeams={channels.myTeams?.()}
        dms={channels.dms()}
        unreads={unread.unreads()}
        users={users.users()}
        activeChannel={channels.activeChannel()}
        onSelectChannel={channels.setActiveChannel}
        latestFeedActive={channels.activeView?.() === 'feed'}
        onOpenLatestFeed={canHistory() ? () => channels.openLatestFeed?.() : undefined}
        statsActive={channels.activeView?.() === 'stats'}
        onOpenStats={canHistory() ? () => channels.openStats?.() : undefined}
        currentUsername={username()}
        onNewDM={() => setDmDialogOpen(true)}
        onNewChannel={() => {
          setCreateChannelParent(null);
          setCreateChannelOpen(true);
        }}
        onNewSubChannel={(parent) => {
          setCreateChannelParent(parent);
          setCreateChannelOpen(true);
        }}
        onToggleStar={(ch, starred) => void channels.setChannelStarred(ch, starred).catch(() => {})}
        onJoinChannel={handleJoinChannel}
        onOpenSettings={() => setSettingsOpen(true)}
        onMarkAllRead={() => void unread.markAllRead()}
        soundEnabled={soundEnabled()}
        onToggleSound={isAndroidShell() ? undefined : () => toggleSound()}
        can={permissions.can}
      />
      <CreateChannelDialog
        open={createChannelOpen()}
        parentChannel={createChannelParent()}
        onCreate={handleCreateChannel}
        onClose={() => {
          setCreateChannelOpen(false);
          setCreateChannelParent(null);
        }}
      />
      <DMDialog
        users={users.users()}
        currentUsername={username()}
        open={dmDialogOpen()}
        onSelect={handleDMSelect}
        onClose={() => setDmDialogOpen(false)}
      />
      <SettingsDialog
        open={settingsOpen()}
        canAdminister={permissions.can('manage_roles')}
        channels={channels.channels()}
        onViewArchivedChannel={(ch) => {
          channels.openArchivedChannel?.(ch);
          setSettingsOpen(false);
        }}
        onChannelNotify={(ch, change) => channels.setChannelNotify(ch, change)}
        onUsersChanged={() => {
          getClient().users().then((u) => users.setUsers?.(u)).catch(() => {});
        }}
        onChannelsChanged={() => {
          getClient().channels().then((c) => channels.setChannels?.(c)).catch(() => {});
        }}
        onClose={() => setSettingsOpen(false)}
      />
    </>
  );
}
