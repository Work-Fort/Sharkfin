// SPDX-License-Identifier: Apache-2.0
import '@voidable/theme';
import '@voidable/theme/themes/aurora.css';
import '@voidable/ui';
import './styles/chat.css';

import { Match, Show, Switch, createEffect, createSignal, onCleanup, onSettled } from 'solid-js';
import { render } from '@solidjs/web';
import { ChannelSidebar } from './components/sidebar';
import { SharkfinChat } from './components/chat';
import { OfflineStart } from './components/pending-messages';
import { CreateChannelDialog, type NewChannelOptions } from './components/create-channel-dialog';
import { DMDialog } from './components/dm-dialog';
import { addActivityArea } from './lib/ui-activity';
import { ProfileDialogs, type ProfileDialog } from './components/profile-menu';
import { PersonAvatar } from './components/sender-avatar';
import { SettingsDialog } from './components/settings-dialog';
import { SoundToggleButton } from './components/sound-toggle';
import { getClient } from './client';
import { availableTeams } from './lib/team-sections';
import { connectionState, getStores, initApp, loading, setCurrentUsername } from './stores';
import type { BroadcastMessage, Channel, ChannelTeam } from '@workfort/sharkfin-client';
import { attachmentSummary } from './lib/attachments';
import { dmPeerName } from './lib/dm';
import { channelLabelOf } from './lib/channel-tree';
import { popupTitle } from './lib/popup';
import { buildLoginUrl, parseDeepLink } from './lib/deeplink';
import { isUnsafeToReload, updateAvailable } from './lib/rollout';
import {
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  loadSidebarWidth,
  saveSidebarWidth,
  watchSidebarWidth,
} from './lib/sidebar-width';
import { isAndroidShell, soundEnabled, toggleSound } from './lib/sound';
import { domEvent, voidEvents } from './lib/void-events';
import { loadLastChannel, saveLastChannel } from './lib/last-channel';
import { navEntryFromUrl } from './lib/nav-history';
import { getOutbox } from './stores/outbox';

export { buildLoginUrl };

function getInitialStandaloneRoute(): string | undefined {
  if (typeof window === 'undefined') return undefined;
  if (parseDeepLink(window.location.href)) {
    return `${window.location.pathname}${window.location.search}${window.location.hash}`;
  }
  // Chat opens the Latest feed (?view=feed), Stats (/stats), Storage (/chat/storage) and Decisions (/chat/decisions) from the page URL.
  const view = navEntryFromUrl(window.location)?.view;
  if (view === 'feed' || view === 'stats' || view === 'storage' || view === 'decisions') return undefined;
  const saved = loadLastChannel();
  return saved ? `/?channel=${encodeURIComponent(saved)}` : undefined;
}

interface SessionIdentity {
  id: string;
  username: string;
  display_name?: string;
  type: string;
  role: string;
  groups?: string[];
}

interface SessionResponse {
  auth_method: string;
  expires_at?: string;
  identity: SessionIdentity;
}

type BootPhase =
  | { state: 'checking' }
  | { state: 'unauthenticated' }
  | { state: 'error'; message: string }
  | { state: 'offline' }
  | { state: 'ready'; identity: SessionIdentity };

function StandaloneWorkspace(props: { identity: SessionIdentity }) {
  createEffect(
    () => props.identity.username,
    (username) => {
      setCurrentUsername(username);
    },
  );
  const { channels, sidebarOrder, users, handles, unread, permissions, attachmentShares, customMedia, decisions } = getStores();
  const canHistory = () => permissions.can('history');
  const [dmDialogOpen, setDmDialogOpen] = createSignal(false);
  /** Where the channel being created goes; null while the dialog is closed. */
  const [newChannel, setNewChannel] = createSignal<{ parent?: Channel; team?: ChannelTeam } | null>(null);
  const [settingsOpen, setSettingsOpen] = createSignal(false);
  const [profileDialog, setProfileDialog] = createSignal<ProfileDialog>(null);
  const [mobileNavOpen, setMobileNavOpen] = createSignal(false);
  // Only the width to start from: void-sidebar keeps the one the user resizes to.
  const startWidth = loadSidebarWidth();
  let sidebarEl: HTMLElementTagNameMap['void-sidebar'] | undefined;
  const [standaloneRoute, setStandaloneRoute] = createSignal<string | undefined>(getInitialStandaloneRoute());
  const [notifPermission, setNotifPermission] = createSignal<NotificationPermission | 'unsupported'>(
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );

  onCleanup(
    watchSidebarWidth((px) => {
      if (sidebarEl) sidebarEl.width = `${px}px`;
    }),
  );

  /**
   * void-sidebar resets to its `width`, which is the saved one after a reload. Listens on the separator itself, so
   * it runs before the sidebar handles the same event.
   */
  function resetSidebarWidth() {
    if (sidebarEl) sidebarEl.width = `${DEFAULT_SIDEBAR_WIDTH}px`;
    saveSidebarWidth(DEFAULT_SIDEBAR_WIDTH);
  }

  const label = () => props.identity.display_name || props.identity.username;

  async function requestNotifPermission() {
    if (typeof Notification === 'undefined') return;
    try {
      const result = await Notification.requestPermission();
      setNotifPermission(result);
    } catch {
      // Ignore permission request failures.
    }
  }

  onSettled(() => {
    if (typeof window === 'undefined') return;

    const client = getClient();
    const onAlertMessage = (raw: unknown) => {
      const msg = raw as BroadcastMessage;
      const title = popupTitle(
        msg,
        props.identity.username,
        channelLabelOf(channels.channels(), msg.channel),
      );
      if (!title) return;
      if (typeof document !== 'undefined' && !document.hidden && document.hasFocus()) return;
      if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return;

      const n = new Notification(title, {
        body: msg.body.slice(0, 200) || attachmentSummary(msg.attachments),
        tag: `sharkfin-${msg.channel}-${msg.id}`,
      });
      n.onclick = () => {
        window.focus();
        window.dispatchEvent(
          new CustomEvent('workfort:deep-link', {
            detail: msg.seq ? { channel: msg.channel, seq: msg.seq } : { channel: msg.channel, messageId: msg.id },
          }),
        );
        n.close();
      };
    };
    client.on('message', onAlertMessage);

    const mqlDesktop =
      typeof window.matchMedia === 'function' ? window.matchMedia('(min-width: 641px)') : null;
    const onResizeDesktop = () => {
      if (mqlDesktop?.matches) setMobileNavOpen(false);
    };
    mqlDesktop?.addEventListener?.('change', onResizeDesktop);

    return () => {
      client.off('message', onAlertMessage);
      mqlDesktop?.removeEventListener?.('change', onResizeDesktop);
    };
  });

  createEffect(updateAvailable, (update) => {
    if (!update || typeof window === 'undefined') return;
    const tryReload = () => {
      if (!isUnsafeToReload()) {
        window.location.reload();
      }
    };
    tryReload();
    const timer = window.setInterval(tryReload, 2000);
    // Nothing has the focus until it arrives in the next field, which may be one that must not be reloaded.
    let left: number | undefined;
    const onFocusOut = () => {
      window.clearTimeout(left);
      left = window.setTimeout(tryReload);
    };
    window.addEventListener('focusout', onFocusOut);
    return () => {
      window.clearInterval(timer);
      window.clearTimeout(left);
      window.removeEventListener('focusout', onFocusOut);
    };
  });

  createEffect(
    () => ({
      active: channels.activeChannel(),
      dmList: channels.dms(),
      chList: channels.channels(),
      totalMentions: unread.totalMentions(),
      totalUnread: unread.totalUnread(),
      me: props.identity.username,
    }),
    ({ active, dmList, chList, totalMentions, totalUnread, me }) => {
      const activeDm = dmList.find((d) => d.channel === active);
      const prefix = totalMentions > 0 ? `(@${totalMentions}) ` : totalUnread > 0 ? `(${totalUnread}) ` : '';
      const baseTitle = !active
        ? 'Chat'
        : activeDm
          ? `@${dmPeerName(activeDm, me)} - Chat`
          : `#${channelLabelOf(chList, active)} - Chat`;
      if (typeof document !== 'undefined') {
        document.title = `${prefix}${baseTitle}`;
      }

      if (!active || typeof window === 'undefined') {
        return;
      }

      // The page URL and browser history are kept by Chat (lib/nav-history).
      const chObj = chList.find((c) => c.name === active);
      saveLastChannel(chObj?.uuid || active);
    },
  );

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
    <div class="sf-standalone">
      <void-nav-bar>
        <void-hamburger
          class="sf-standalone__menu-btn"
          size="sm"
          aria-label="Toggle conversations"
          open={mobileNavOpen() || undefined}
          ref={voidEvents('void-hamburger', {
            'void-open': () => setMobileNavOpen(true),
            'void-close': () => setMobileNavOpen(false),
          })}
        />
        <void-brand>
          <a href="/">Chat</a>
        </void-brand>
        <void-spacer />
        <Show when={!isAndroidShell()}>
          <SoundToggleButton
            enabled={soundEnabled()}
            showLabel={true}
            onToggle={() => toggleSound()}
          />
        </Show>
        <Show when={notifPermission() === 'default'}>
          <void-button
            variant="ghost"
            size="sm"
            aria-label="Enable alerts"
            title="Enable alerts"
            ref={voidEvents('void-button', { 'void-click': () => void requestNotifPermission() })}
          >
            <svg class="sf-standalone__nav-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
              <path d="M13.73 21a2 2 0 0 1-3.46 0" />
            </svg>
            <span class="sf-standalone__nav-label">Enable alerts</span>
          </void-button>
        </Show>
        <div class="sf-standalone__user">
          <PersonAvatar
            size="sm"
            username={props.identity.username}
            user={
              users.users().find((u) => u.username === props.identity.username) ??
              { username: props.identity.username, displayName: props.identity.display_name, online: true, type: 'user' }
            }
          />
          <span class="sf-standalone__username">{label()}</span>
        </div>
        <void-button
          variant="ghost"
          size="sm"
          aria-label="Sign out"
          title="Sign out"
          onClick={() => {
            window.location.href = '/auth/logout';
          }}
          ref={voidEvents('void-button', {
            'void-click': () => {
              window.location.href = '/auth/logout';
            },
          })}
        >
          <svg class="sf-standalone__nav-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
            <polyline points="16 17 21 12 16 7" />
            <line x1="21" y1="12" x2="9" y2="12" />
          </svg>
          <span class="sf-standalone__nav-label">Sign out</span>
        </void-button>
      </void-nav-bar>

      <Show when={updateAvailable()}>
        <void-banner color="info">
          <void-banner-description>
            A new version of Chat is ready. Refreshing automatically once idle.
          </void-banner-description>
          <void-banner-actions>
            <void-button
              size="sm"
              variant="filled"
              ref={voidEvents('void-button', { 'void-click': () => window.location.reload() })}
            >
              Refresh now
            </void-button>
          </void-banner-actions>
        </void-banner>
      </Show>

      <div class="sf-standalone__body">
        <void-sidebar
          class="sf-standalone__sidebar"
          resizable
          width={`${startWidth}px`}
          min-width={`${MIN_SIDEBAR_WIDTH}px`}
          max-width={`${MAX_SIDEBAR_WIDTH}px`}
          ref={[
            (el: HTMLElementTagNameMap['void-sidebar']) => (sidebarEl = el),
            voidEvents('void-sidebar', { 'void-resize': (e) => saveSidebarWidth(parseFloat(e.detail.width)) }),
          ]}
        >
          <ChannelSidebar
            channels={channels.channels()}
            order={sidebarOrder}
            myTeams={channels.myTeams?.()}
            dms={channels.dms()}
            unreads={unread.unreads()}
            users={users.users()}
            activeChannel={channels.activeChannel()}
            onSelectChannel={(ch) => channels.setActiveChannel(ch)}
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
            currentUsername={props.identity.username}
            currentDisplayName={props.identity.display_name}
            onSetStatus={() => setProfileDialog('status')}
            onProfilePicture={() => setProfileDialog('picture')}
            soundEnabled={soundEnabled()}
            onToggleSound={isAndroidShell() ? undefined : () => toggleSound()}
            onNewDM={() => setDmDialogOpen(true)}
            onNewChannel={() => setNewChannel({})}
            onNewSubChannel={(parent) => setNewChannel({ parent })}
            onNewTeamChannel={(team) => setNewChannel({ team })}
            onToggleStar={(ch, starred) => void channels.setChannelStarred(ch, starred).catch(() => {})}
            onOpenSettings={() => setSettingsOpen(true)}
            onMarkAllRead={() => void unread.markAllRead()}
            can={(p) => permissions.can(p)}
          />
          <void-sidebar-separator
            title="Drag to resize sidebar (double-click to reset)"
            ref={[
              domEvent('dblclick', resetSidebarWidth),
              domEvent('keydown', (e) => {
                if (e.key === 'Enter') resetSidebarWidth();
              }),
            ]}
          />
        </void-sidebar>

        <void-drawer
          class="sf-standalone__drawer"
          side="left"
          size="sm"
          open={mobileNavOpen() || undefined}
          ref={voidEvents('void-drawer', {
            // The filter box, not the first button above it. The drawer skips a void-input with autofocus (Voidable 0.82.1).
            'void-open': (e) => {
              const drawer = e.currentTarget as HTMLElement;
              // Menus inside the drawer send the event too.
              if (e.target === drawer) drawer.querySelector<HTMLElement>('.sf-sidebar void-input input')?.focus();
            },
            'void-close': () => setMobileNavOpen(false),
          })}
        >
          <void-drawer-title>Conversations</void-drawer-title>
          <void-drawer-body>
            <ChannelSidebar
              channels={channels.channels()}
              order={sidebarOrder}
              myTeams={channels.myTeams?.()}
              dms={channels.dms()}
              unreads={unread.unreads()}
              users={users.users()}
              activeChannel={channels.activeChannel()}
              onSelectChannel={(ch) => {
                channels.setActiveChannel(ch);
                setMobileNavOpen(false);
              }}
              latestFeedActive={channels.activeView?.() === 'feed'}
              onOpenLatestFeed={
                canHistory()
                  ? () => {
                      channels.openLatestFeed?.();
                      setMobileNavOpen(false);
                    }
                  : undefined
              }
              statsActive={channels.activeView?.() === 'stats'}
              onOpenStats={
                canHistory()
                  ? () => {
                      channels.openStats?.();
                      setMobileNavOpen(false);
                    }
                  : undefined
              }
              decisionsActive={channels.activeView?.() === 'decisions'}
              decisionsCount={decisions?.openCount()}
              onOpenSearch={
                canHistory()
                  ? () => {
                      channels.setSearchOpen?.(true);
                      setMobileNavOpen(false);
                    }
                  : undefined
              }
              onOpenDecisions={
                canHistory()
                  ? () => {
                      channels.openDecisions?.();
                      setMobileNavOpen(false);
                    }
                  : undefined
              }
              storageActive={channels.activeView?.() === 'storage'}
              onOpenStorage={
                canHistory()
                  ? () => {
                      channels.openStorage?.();
                      setMobileNavOpen(false);
                    }
                  : undefined
              }
              currentUsername={props.identity.username}
              currentDisplayName={props.identity.display_name}
              onSetStatus={() => {
                setMobileNavOpen(false);
                setProfileDialog('status');
              }}
              onProfilePicture={() => {
                setMobileNavOpen(false);
                setProfileDialog('picture');
              }}
              soundEnabled={soundEnabled()}
              onToggleSound={isAndroidShell() ? undefined : () => toggleSound()}
              onNewDM={() => {
                setMobileNavOpen(false);
                setDmDialogOpen(true);
              }}
              onNewChannel={() => {
                setMobileNavOpen(false);
                setNewChannel({});
              }}
              onNewSubChannel={(parent) => {
                setMobileNavOpen(false);
                setNewChannel({ parent });
              }}
              onNewTeamChannel={(team) => {
                setMobileNavOpen(false);
                setNewChannel({ team });
              }}
              onToggleStar={(ch, starred) => void channels.setChannelStarred(ch, starred).catch(() => {})}
              onOpenSettings={() => {
                setMobileNavOpen(false);
                setSettingsOpen(true);
              }}
              onMarkAllRead={() => void unread.markAllRead()}
              can={(p) => permissions.can(p)}
            />
          </void-drawer-body>
        </void-drawer>

        <DMDialog
          users={users.users()}
          currentUsername={props.identity.username}
          open={dmDialogOpen()}
          onSelect={handleDMSelect}
          onClose={() => setDmDialogOpen(false)}
        />
        <CreateChannelDialog
          open={newChannel() !== null}
          parentChannel={newChannel()?.parent}
          team={newChannel()?.team}
          teams={permissions.can('set_channel_team') ? availableTeams(channels.channels(), channels.myTeams?.()) : []}
          onCreate={handleCreateChannel}
          onClose={() => setNewChannel(null)}
        />
        <ProfileDialogs
          open={profileDialog()}
          client={getClient()}
          users={users}
          username={props.identity.username}
          displayName={props.identity.display_name}
          customMedia={customMedia}
          onClose={() => setProfileDialog(null)}
        />
        <SettingsDialog
          open={settingsOpen()}
          canAdminister={permissions.can('manage_roles')}
          customMedia={customMedia}
          canSetLimits={attachmentShares.canConfigure()}
          channels={channels.channels()}
          users={users.users()}
          currentUsername={props.identity.username}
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

        <main class="sf-standalone__main">
          <h1 class="sf-visually-hidden">Chat</h1>
          <SharkfinChat
            connected={connectionState() === 'connected'}
            route={standaloneRoute()}
            username={props.identity.username}
          />
        </main>
      </div>
    </div>
  );
}

function StandaloneApp() {
  const [phase, setPhase] = createSignal<BootPhase>({ state: 'checking' });

  const errorPhase = () => {
    const p = phase();
    return p.state === 'error' ? p : undefined;
  };

  const readyPhase = () => {
    const p = phase();
    return p.state === 'ready' ? p : undefined;
  };

  async function bootstrap(quiet = false) {
    if (!quiet) setPhase({ state: 'checking' });
    try {
      const res = await fetch('/api/v1/auth/session', { credentials: 'same-origin' });
      if (res.status === 401) {
        setPhase({ state: 'unauthenticated' });
        return;
      }
      if (res.status >= 502 && res.status <= 504) {
        setPhase({ state: 'offline' });
        return;
      }
      if (!res.ok) {
        setPhase({ state: 'error', message: `Session check failed (${res.status}).` });
        return;
      }
      const data = (await res.json()) as SessionResponse;
      if (!data.identity?.username) {
        setPhase({ state: 'unauthenticated' });
        return;
      }
      getOutbox().setUser(data.identity.username);
      try {
        await initApp();
      } catch {
        // Signed in, so it is the connection.
        setPhase({ state: 'offline' });
        return;
      }
      setPhase({ state: 'ready', identity: data.identity });
    } catch (err) {
      if (err instanceof TypeError) {
        // How fetch reports a network failure.
        setPhase({ state: 'offline' });
        return;
      }
      setPhase({
        state: 'error',
        message: err instanceof Error ? err.message : 'Unable to connect to Chat.',
      });
    }
  }

  onSettled(() => {
    void bootstrap();
  });

  return (
    <Switch>
      <Match when={phase().state === 'checking' || (phase().state === 'ready' && loading())}>
        <div class="sf-standalone__center">
          <void-stack gap="inside" class="sf-standalone__center-stack">
            <void-spinner size="lg" />
            <span class="sf-muted">Connecting to Chat...</span>
          </void-stack>
        </div>
      </Match>
      <Match when={phase().state === 'offline'}>
        <div class="sf-standalone">
          <OfflineStart retry={() => bootstrap(true)} />
        </div>
      </Match>
      <Match when={phase().state === 'unauthenticated'}>
        <div class="sf-standalone__center">
          <void-card variant="bordered" class="sf-standalone__auth-card">
            <void-card-header>
              <void-card-title>Chat</void-card-title>
              <void-card-description>
                Sign in to access channels and direct messages.
              </void-card-description>
            </void-card-header>
            <void-card-body>
              <void-actions>
                <void-button
                  variant="filled"
                  onClick={() => {
                    window.location.href = buildLoginUrl();
                  }}
                  ref={voidEvents('void-button', {
                    'void-click': () => {
                      window.location.href = buildLoginUrl();
                    },
                  })}
                >
                  Sign in with SSO
                </void-button>
              </void-actions>
            </void-card-body>
          </void-card>
        </div>
      </Match>
      <Match when={errorPhase()}>
        {(err) => (
          <div class="sf-standalone__center">
            <void-card variant="bordered" class="sf-standalone__auth-card">
              <void-card-header>
                <void-card-title>Connection Error</void-card-title>
                <void-card-description>{err().message}</void-card-description>
              </void-card-header>
              <void-card-body>
                <void-actions>
                  <void-button variant="filled" onClick={() => void bootstrap()}>
                    Retry
                  </void-button>
                  <void-button
                    variant="ghost"
                    onClick={() => {
                      window.location.href = buildLoginUrl();
                    }}
                    ref={voidEvents('void-button', {
                      'void-click': () => {
                        window.location.href = buildLoginUrl();
                      },
                    })}
                  >
                    Sign in again
                  </void-button>
                </void-actions>
              </void-card-body>
            </void-card>
          </div>
        )}
      </Match>
      <Match when={readyPhase()}>
        {(ready) => <StandaloneWorkspace identity={ready().identity} />}
      </Match>
    </Switch>
  );
}

const root = document.getElementById('root');
if (root) {
  addActivityArea(document.documentElement); // the whole page is Sharkfin
  render(() => <StandaloneApp />, root);
}
