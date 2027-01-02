// SPDX-License-Identifier: Apache-2.0
import { render } from '@solidjs/web';
import { SharkfinChat } from './components/chat';
import { ChannelSidebar } from './components/sidebar';
import { SidebarShapes } from './components/loading-shapes';
import { CreateChannelDialog, type NewChannelOptions } from './components/create-channel-dialog';
import { DMDialog } from './components/dm-dialog';
import { ProfileDialogs, type ProfileDialog } from './components/profile-menu';
import { SettingsDialog } from './components/settings-dialog';
import { connectionState, getStores, loading, setCurrentUsername } from './stores';
import type { Channel, ChannelTeam, UnreadCount } from '@workfort/sharkfin-client';
import { getClient } from './client';
import { availableTeams } from './lib/team-sections';
import { Show, createEffect, createMemo, createSignal, onSettled, type Accessor } from 'solid-js';
import { ensureSessionIdentity, sessionUsername } from './lib/session-identity';
import { isAndroidShell, soundEnabled, toggleSound } from './lib/sound';
import { syncMfeBusyAttribute } from './lib/rollout';
import { acquireSoundListener } from './lib/sound-listener';
import { addActivityArea } from './lib/ui-activity';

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
  const removeArea = addActivityArea(el);
  roots.set(el, () => {
    removeArea();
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
      when={!loading() && getStores().channels.loaded?.() !== false}
      fallback={<SidebarShapes />}
    >
      <SidebarLoaded />
    </Show>
  );
}

export function mountSidebar(el: HTMLElement) {
  const dispose = render(() => <SidebarContent />, el);
  const removeArea = addActivityArea(el);
  roots.set(el, () => {
    removeArea();
    dispose();
  });
}

export function unmountSidebar(el: HTMLElement) {
  const dispose = roots.get(el);
  if (dispose) {
    dispose();
    roots.delete(el);
  }
}

/** True from the first time `open` is: a dialog is mounted when it is first opened, and then stays, to close as usual. */
function onceOpen(open: Accessor<boolean>): Accessor<boolean> {
  return createMemo<boolean>((was) => Boolean(was || open()));
}

function SidebarLoaded() {
  const { channels, sidebarOrder, users, handles, unread, permissions, attachmentShares, customMedia, decisions } = getStores();
  const canHistory = () => permissions.can('history');
  const username = useMfUsername();
  useSyncStoreUsername(username);
  const [dmDialogOpen, setDmDialogOpen] = createSignal(false);
  /** Where the channel being created goes; null while the dialog is closed. */
  const [newChannel, setNewChannel] = createSignal<{ parent?: Channel; team?: ChannelTeam } | null>(null);
  const [settingsOpen, setSettingsOpen] = createSignal(false);

  const [profileDialog, setProfileDialog] = createSignal<ProfileDialog>(null);

  const newChannelMounted = onceOpen(() => newChannel() !== null);
  const dmDialogMounted = onceOpen(dmDialogOpen);
  const settingsMounted = onceOpen(settingsOpen);

  async function handleDMSelect(username: string) {
    setDmDialogOpen(false);
    const result = await getClient().dmOpen(username);
    channels.setActiveChannel(result.channel);
    channels.refreshDms().catch(() => {});
  }

  // Rejects when the server refuses: the dialog stays open and says why.
  async function handleCreateChannel(name: string, isPublic: boolean, opts: NewChannelOptions) {
    const created = await getClient().createChannel(name, isPublic, opts);
    setNewChannel(null);
    channels.refreshChannels().catch(() => {});
    channels.setActiveChannel(created?.name || name);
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
        decisionsActive={channels.activeView?.() === 'decisions'}
        decisionsCount={decisions?.openCount()}
        onOpenDecisions={canHistory() ? () => channels.openDecisions?.() : undefined}
        onOpenSearch={canHistory() ? () => channels.setSearchOpen?.(true) : undefined}
        storageActive={channels.activeView?.() === 'storage'}
        onOpenStorage={canHistory() ? () => channels.openStorage?.() : undefined}
        currentUsername={username()}
        onSetStatus={() => setProfileDialog('status')}
        onProfilePicture={() => setProfileDialog('picture')}
        onNewDM={() => setDmDialogOpen(true)}
        onNewChannel={() => setNewChannel({})}
        onNewSubChannel={(parent) => setNewChannel({ parent })}
        onNewTeamChannel={(team) => setNewChannel({ team })}
        onToggleStar={(ch, starred) => void channels.setChannelStarred(ch, starred).catch(() => {})}
        order={sidebarOrder}
        onOpenSettings={() => setSettingsOpen(true)}
        onMarkAllRead={() => void unread.markAllRead()}
        soundEnabled={soundEnabled()}
        onToggleSound={isAndroidShell() ? undefined : () => toggleSound()}
        can={permissions.can}
      />
      <Show when={newChannelMounted()}>
        <CreateChannelDialog
          open={newChannel() !== null}
          parentChannel={newChannel()?.parent}
          team={newChannel()?.team}
          teams={permissions.can('set_channel_team') ? availableTeams(channels.channels(), channels.myTeams?.()) : []}
          onCreate={handleCreateChannel}
          onClose={() => setNewChannel(null)}
        />
      </Show>
      <Show when={dmDialogMounted()}>
        <DMDialog
          users={users.users()}
          currentUsername={username()}
          open={dmDialogOpen()}
          onSelect={handleDMSelect}
          onClose={() => setDmDialogOpen(false)}
        />
      </Show>
      <ProfileDialogs
        open={profileDialog()}
        client={getClient()}
        users={users}
        username={username()}
        customMedia={customMedia}
        onClose={() => setProfileDialog(null)}
      />
      <Show when={settingsMounted()}>
        <SettingsDialog
          open={settingsOpen()}
          canAdminister={permissions.can('manage_roles')}
          customMedia={customMedia}
          canSetLimits={attachmentShares.canConfigure()}
          channels={channels.channels()}
          users={users.users()}
          currentUsername={username()}
          onGroupsChanged={() => void handles.refresh()}
          onViewArchivedChannel={(ch) => {
            channels.openArchivedChannel?.(ch);
            setSettingsOpen(false);
          }}
          onChannelNotify={(ch, change) => channels.setChannelNotify(ch, change)}
          onUsersChanged={() => {
            getClient().users().then((u) => users.setUsers?.(u)).catch(() => {});
          }}
          onChannelsChanged={() => {
            channels.refreshChannels().catch(() => {});
          }}
          onShareAddressSaved={() => void attachmentShares.refresh()}
          onClose={() => setSettingsOpen(false)}
        />
      </Show>
    </>
  );
}
