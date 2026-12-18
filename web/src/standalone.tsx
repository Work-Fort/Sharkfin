// SPDX-License-Identifier: Apache-2.0
import '@voidable/theme';
import '@voidable/theme/themes/aurora.css';
import '@voidable/ui';
import './styles/chat.css';

import { Match, Show, Switch, createEffect, createSignal, onCleanup, onSettled } from 'solid-js';
import { render } from '@solidjs/web';
import { ChannelSidebar } from './components/sidebar';
import { SharkfinChat } from './components/chat';
import { CreateChannelDialog } from './components/create-channel-dialog';
import { DMDialog } from './components/dm-dialog';
import { SettingsDialog } from './components/settings-dialog';
import { SoundToggleButton } from './components/sound-toggle';
import { getClient } from './client';
import { connectionState, getStores, initApp, loading, setCurrentUsername } from './stores';
import type { BroadcastMessage, Channel } from '@workfort/sharkfin-client';
import { initialsFor } from './lib/date';
import { attachmentSummary } from './lib/attachments';
import { dmPeerName } from './lib/dm';
import { buildLoginUrl, parseDeepLink } from './lib/deeplink';
import { isUnsafeToReload, updateAvailable } from './lib/rollout';
import {
  DEFAULT_SIDEBAR_WIDTH,
  MAX_SIDEBAR_WIDTH,
  MIN_SIDEBAR_WIDTH,
  clampSidebarWidth,
  loadSidebarWidth,
  saveSidebarWidth,
} from './lib/sidebar-width';
import { isAndroidShell, soundEnabled, toggleSound } from './lib/sound';
import { voidEvents } from './lib/void-events';
import { loadLastChannel, saveLastChannel } from './lib/last-channel';

export { buildLoginUrl };

function getInitialStandaloneRoute(): string | undefined {
  if (typeof window === 'undefined') return undefined;
  if (parseDeepLink(window.location.href)) {
    return `${window.location.pathname}${window.location.search}${window.location.hash}`;
  }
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
  | { state: 'ready'; identity: SessionIdentity };

function StandaloneWorkspace(props: { identity: SessionIdentity }) {
  createEffect(
    () => props.identity.username,
    (username) => {
      setCurrentUsername(username);
    },
  );
  const { channels, users, unread, permissions } = getStores();
  const canHistory = () => permissions.can('history');
  const [dmDialogOpen, setDmDialogOpen] = createSignal(false);
  const [createChannelOpen, setCreateChannelOpen] = createSignal(false);
  const [createChannelParent, setCreateChannelParent] = createSignal<Channel | null>(null);
  const [settingsOpen, setSettingsOpen] = createSignal(false);
  const [mobileNavOpen, setMobileNavOpen] = createSignal(false);
  const [sidebarWidth, setSidebarWidth] = createSignal(loadSidebarWidth());
  const [resizingSidebar, setResizingSidebar] = createSignal(false);
  const [standaloneRoute, setStandaloneRoute] = createSignal<string | undefined>(getInitialStandaloneRoute());
  const [notifPermission, setNotifPermission] = createSignal<NotificationPermission | 'unsupported'>(
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );
  let fromPopstate = false;
  let stopResizeDrag: (() => void) | null = null;

  onCleanup(() => {
    stopResizeDrag?.();
  });

  function handleResizeStart(e: PointerEvent) {
    if (e.button !== 0 || typeof window === 'undefined') return;
    e.preventDefault();
    stopResizeDrag?.();

    const startX = e.clientX;
    const startWidth = sidebarWidth();
    setResizingSidebar(true);

    const onMove = (ev: PointerEvent) => {
      setSidebarWidth(clampSidebarWidth(startWidth + (ev.clientX - startX)));
    };
    const cleanup = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
      stopResizeDrag = null;
      setResizingSidebar(false);
    };
    const onUp = () => {
      cleanup();
      saveSidebarWidth(sidebarWidth());
    };

    stopResizeDrag = cleanup;
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }

  function handleResizeReset() {
    setSidebarWidth(DEFAULT_SIDEBAR_WIDTH);
    saveSidebarWidth(DEFAULT_SIDEBAR_WIDTH);
  }

  function handleResizeKeyDown(e: KeyboardEvent) {
    let next: number | null = null;
    if (e.key === 'ArrowLeft') next = clampSidebarWidth(sidebarWidth() - 16);
    else if (e.key === 'ArrowRight') next = clampSidebarWidth(sidebarWidth() + 16);
    else if (e.key === 'Home') next = MIN_SIDEBAR_WIDTH;
    else if (e.key === 'End') next = MAX_SIDEBAR_WIDTH;
    else if (e.key === '0' || e.key === 'Enter') next = DEFAULT_SIDEBAR_WIDTH;
    if (next === null) return;
    e.preventDefault();
    setSidebarWidth(next);
    saveSidebarWidth(next);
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
    const onPopState = () => {
      const target = parseDeepLink(window.location.href);
      if (!target) return;
      if (target.channel) {
        const ch = channels.channels().find((c) => c.uuid === target.channel || c.name === target.channel);
        const dm = channels.dms().find((d) => d.channel === target.channel);
        const resolved = ch?.name ?? dm?.channel;
        if (resolved && channels.activeChannel() !== resolved) {
          fromPopstate = true;
          channels.setActiveChannel(resolved);
        }
      }
      if (target.seq != null || target.messageId != null) {
        window.dispatchEvent(
          new CustomEvent('workfort:deep-link', {
            detail: {
              rawRoute: window.location.href,
              channel: target.channel,
              ...(target.seq != null ? { seq: target.seq } : { messageId: target.messageId }),
            },
          }),
        );
      }
    };
    window.addEventListener('popstate', onPopState);

    const client = getClient();
    const onAlertMessage = (raw: unknown) => {
      const msg = raw as BroadcastMessage;
      const me = props.identity.username;
      if (!me || msg.from === me) return;
      const isDM = msg.channelType === 'dm';
      const isMention = Array.isArray(msg.mentions) && msg.mentions.includes(me);
      if (!isDM && !isMention) return;
      if (typeof document !== 'undefined' && !document.hidden && document.hasFocus()) return;
      if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return;

      const title = isDM ? `DM from ${msg.from}` : `${msg.from} mentioned you in #${msg.channel}`;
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
      window.removeEventListener('popstate', onPopState);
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
    window.addEventListener('focusout', tryReload);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener('focusout', tryReload);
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
        ? 'Sharkfin'
        : activeDm
          ? `@${dmPeerName(activeDm, me)} — Sharkfin`
          : `#${active} — Sharkfin`;
      if (typeof document !== 'undefined') {
        document.title = `${prefix}${baseTitle}`;
      }

      if (!active || typeof window === 'undefined') {
        return;
      }

      const chObj = chList.find((c) => c.name === active);

      saveLastChannel(chObj?.uuid || active);

      const currentTarget = parseDeepLink(window.location.href);
      const basePath = window.location.pathname.startsWith('/ui/') ? '/ui/' : '/';
      const keepMsgId =
        currentTarget?.channel !== active
          ? ''
          : currentTarget.seq != null
            ? `&seq=${currentTarget.seq}`
            : currentTarget.messageId != null
              ? `&message_id=${currentTarget.messageId}`
              : '';
      const nextUrl = `${basePath}?channel=${encodeURIComponent(active)}${keepMsgId}`;
      const currentRelative = `${window.location.pathname}${window.location.search}`;
      if (currentRelative === nextUrl) {
        fromPopstate = false;
        return;
      }

      const prevRef = currentTarget?.channel;
      const prevStillExists =
        prevRef != null &&
        (chList.some((c) => c.name === prevRef || c.uuid === prevRef) ||
          dmList.some((d) => d.channel === prevRef));
      const shouldReplace =
        fromPopstate ||
        !prevRef ||
        !prevStillExists ||
        window.location.pathname.startsWith('/channels/') ||
        window.location.pathname.startsWith('/c/');
      fromPopstate = false;
      if (shouldReplace) {
        window.history.replaceState(null, '', nextUrl);
      } else {
        window.history.pushState(null, '', nextUrl);
      }
    },
  );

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
          <a href="/">Sharkfin</a>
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
          <void-avatar initials={initialsFor(label())} size="sm" />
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
            A new version of Sharkfin is ready — refreshing automatically once idle.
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
        <void-sidebar class="sf-standalone__sidebar" width={`${sidebarWidth()}px`}>
          <ChannelSidebar
            channels={channels.channels()}
            dms={channels.dms()}
            unreads={unread.unreads()}
            users={users.users()}
            activeChannel={channels.activeChannel()}
            onSelectChannel={(ch) => channels.setActiveChannel(ch)}
            latestFeedActive={channels.activeView?.() === 'feed'}
            onOpenLatestFeed={canHistory() ? () => channels.openLatestFeed?.() : undefined}
            currentUsername={props.identity.username}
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
            can={(p) => permissions.can(p)}
            hideTitle={true}
          />
        </void-sidebar>
        <div class="sf-sidebar-resizer-region" role="region" aria-label="Sidebar width">
          <div
            class={['sf-sidebar-resizer', { 'sf-sidebar-resizer--active': resizingSidebar() }]}
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize sidebar"
            aria-valuemin={MIN_SIDEBAR_WIDTH}
            aria-valuemax={MAX_SIDEBAR_WIDTH}
            aria-valuenow={sidebarWidth()}
            tabindex={0}
            title="Drag to resize sidebar (double-click to reset)"
            onPointerDown={handleResizeStart}
            onDblClick={handleResizeReset}
            onKeyDown={handleResizeKeyDown}
          />
        </div>

        <void-drawer
          class="sf-standalone__drawer"
          side="left"
          size="sm"
          open={mobileNavOpen() || undefined}
          ref={voidEvents('void-drawer', { 'void-close': () => setMobileNavOpen(false) })}
        >
          <void-drawer-title>Conversations</void-drawer-title>
          <void-drawer-body>
            <ChannelSidebar
              channels={channels.channels()}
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
              currentUsername={props.identity.username}
              onNewDM={() => {
                setMobileNavOpen(false);
                setDmDialogOpen(true);
              }}
              onNewChannel={() => {
                setMobileNavOpen(false);
                setCreateChannelParent(null);
                setCreateChannelOpen(true);
              }}
              onNewSubChannel={(parent) => {
                setMobileNavOpen(false);
                setCreateChannelParent(parent);
                setCreateChannelOpen(true);
              }}
              onToggleStar={(ch, starred) => void channels.setChannelStarred(ch, starred).catch(() => {})}
              onJoinChannel={(ch) => {
                setMobileNavOpen(false);
                void handleJoinChannel(ch);
              }}
              onOpenSettings={() => {
                setMobileNavOpen(false);
                setSettingsOpen(true);
              }}
              can={(p) => permissions.can(p)}
              hideTitle={true}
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
          open={createChannelOpen()}
          parentChannel={createChannelParent()}
          onCreate={handleCreateChannel}
          onClose={() => {
            setCreateChannelOpen(false);
            setCreateChannelParent(null);
          }}
        />
        <SettingsDialog
          open={settingsOpen()}
          canAdminister={permissions.can('manage_roles')}
          channels={channels.channels()}
          onViewArchivedChannel={(ch) => {
            channels.openArchivedChannel?.(ch);
            setSettingsOpen(false);
          }}
          onUsersChanged={() => {
            getClient().users().then((u) => users.setUsers?.(u)).catch(() => {});
          }}
          onChannelsChanged={() => {
            getClient().channels().then((c) => channels.setChannels?.(c)).catch(() => {});
          }}
          onClose={() => setSettingsOpen(false)}
        />

        <main class="sf-standalone__main">
          <h1 class="sf-visually-hidden">Sharkfin</h1>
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

  async function bootstrap() {
    setPhase({ state: 'checking' });
    try {
      const res = await fetch('/api/v1/auth/session', { credentials: 'same-origin' });
      if (res.status === 401) {
        setPhase({ state: 'unauthenticated' });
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
      await initApp();
      setPhase({ state: 'ready', identity: data.identity });
    } catch (err) {
      setPhase({
        state: 'error',
        message: err instanceof Error ? err.message : 'Unable to connect to Sharkfin.',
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
            <span class="sf-muted">Connecting to Sharkfin...</span>
          </void-stack>
        </div>
      </Match>
      <Match when={phase().state === 'unauthenticated'}>
        <div class="sf-standalone__center">
          <void-card variant="bordered" class="sf-standalone__auth-card">
            <void-card-header>
              <void-card-title>Sharkfin</void-card-title>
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
  render(() => <StandaloneApp />, root);
}
