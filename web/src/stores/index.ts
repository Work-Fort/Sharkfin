// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, createRoot, onCleanup } from 'solid-js';
import { resetDeepLinkGuard } from '../lib/deeplink-guard';
import { resetCaretMemory } from '../lib/caret-memory';
import { getClient } from '../client';
import { resetTeamSections } from './team-sections';
import { createChannelStore } from './channels';
import { createSidebarOrderStore } from './sidebar-order';
import { createMessageStore, type RefreshOptions } from './messages';
import { createUserStore } from './users';
import { createHandleStore } from './handles';
import { createHoldStore } from './holds';
import { createUnreadStore } from './unread';
import { createPermissionStore } from './permissions';
import { createReadCursorStore } from './read-cursors';
import { createFeedStore } from './feed';
import { createDecisionsStore } from './decisions';
import { createMediaStore } from './media';
import { createCustomMediaStore } from './custom-media';
import { createUploadStore } from './uploads';
import { createAttachmentLinks } from './attachment-links';
import { createAttachmentShares } from './attachment-shares';
import { createLiveDesignStore } from './live-designs';
import { getOutbox, resetOutbox } from './outbox';
import { fetchSessionUsername, resetSessionIdentity } from '../lib/session-identity';
import { resetSoundListener } from '../lib/sound-listener';

const [connectionState, setConnectionState] = createSignal<'connecting' | 'connected' | 'disconnected'>('connecting');
const [loading, setLoading] = createSignal(true);
const [currentUsername, setCurrentUsername] = createSignal('');

// Mount-counted chat view activity. Stores outlive the Chat view (Scope keeps
// them across route changes), so read/unread handling must know whether a chat
// view is actually mounted. A ref-count keeps overlapping mount/unmount during
// route transitions from clobbering the state.
const [activeViews, setActiveViews] = createSignal(0);

/** True while at least one Chat view is mounted. */
export const viewActive = (): boolean => activeViews() > 0;

/** Registers a mounted Chat view. Pair with leaveChatView(). */
export function enterChatView(): void {
  setActiveViews((n) => n + 1);
}

/** Unregisters a mounted Chat view. */
export function leaveChatView(): void {
  setActiveViews((n) => Math.max(0, n - 1));
}

function isDocumentVisible(): boolean {
  return typeof document === 'undefined' || !document.hidden;
}

// Debounced disconnected state: goes true immediately on disconnect,
// only goes false after 'connected' has been stable for 2 seconds.
// Prevents banner flashing during rapid reconnect cycles.
const [disconnected, setDisconnected] = createSignal(false);
let _reconnectDebounce: ReturnType<typeof setTimeout> | null = null;
let _lastRefreshAt = 0;

// Permissions are created at module level (outside createRoot) so that
// SolidJS components in the shell's render tree can track the signal.
// Signals created inside createRoot are isolated and not tracked by
// computations outside that root.
let _permissions: ReturnType<typeof createPermissionStore> | null = null;

let _stores: ReturnType<typeof createStores> | null = null;
let _dispose: (() => void) | null = null;
let _initPromise: Promise<void> | null = null;
let _detachClientListeners: (() => void) | null = null;

function createStores() {
  const client = getClient();
  const channels = createChannelStore(client);
  const sidebarOrder = createSidebarOrderStore(client);
  const messages = createMessageStore(client, channels.activeChannel);
  const users = createUserStore(client);
  const handles = createHandleStore(client);
  const feed = createFeedStore(client, {
    active: () => channels.activeView() === 'feed',
    isFeedChannel: (name) => Boolean(channels.channels().find((c) => c.name === name && c.member && !c.archived)),
    currentUsername,
  });
  const decisions = createDecisionsStore(client, { active: () => channels.activeView() === 'decisions' });
  const unread = createUnreadStore(
    client,
    channels.readableChannel,
    undefined, // the server only lists channels this user may read
    currentUsername,
    viewActive,
  );
  const readCursors = createReadCursorStore(client, channels.activeChannel);
  const permissions = _permissions!;
  const holds = createHoldStore(client, permissions.can);
  const media = createMediaStore(client, permissions.can);
  const customMedia = createCustomMediaStore(client, permissions.can, channels.myTeams);
  const uploads = createUploadStore(client, { media, sendMessage: messages.sendMessage });
  const attachmentLinks = createAttachmentLinks(client, (urls) => {
    messages.applyAttachmentUrls(urls);
    feed.applyAttachmentUrls(urls);
    decisions.applyAttachmentUrls(urls);
  });
  const attachmentShares = createAttachmentShares(client, permissions.can);
  const liveDesigns = createLiveDesignStore(client, channels.activeChannel, () => connectionState() !== 'disconnected');
  const outbox = getOutbox();
  outbox.setWhoami(fetchSessionUsername);
  outbox.setDeliver((channel, body, idempotencyKey, custom) =>
    messages.sendMessage(body, { channel, idempotencyKey, ...custom }),
  );
  outbox.setConnected(connectionState() === 'connected');
  // Runs again once the hosts have told us who is signed in: only then may queued messages go out.
  createEffect(currentUsername, (name) => outbox.setUser(name));
  return { channels, sidebarOrder, messages, users, handles, unread, readCursors, feed, decisions, permissions, holds, media, customMedia, uploads, attachmentLinks, attachmentShares, liveDesigns, outbox };
}

function refreshAll(messageOpts?: Pick<RefreshOptions, 'resetToLatest' | 'after'>): void {
  if (!_stores) return;
  _lastRefreshAt = Date.now();
  const stores = _stores;
  const client = getClient();
  const activeCh = stores.channels.readableChannel();

  stores.channels.refreshChannels().catch(() => {});
  stores.sidebarOrder.refresh().catch(() => {});
  stores.channels.refreshMyTeams?.();
  stores.channels.refreshDms().catch(() => {});
  stores.users.refresh();
  stores.handles.refresh().catch(() => {});
  client
    .unreadCounts()
    .then((counts) => {
      const currentCh = stores.channels.readableChannel();
      stores.unread.setUnreads?.(
        currentCh && viewActive() && isDocumentVisible()
          ? counts.map((u) =>
              u.channel === currentCh ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
            )
          : counts,
      );
    })
    .catch(() => {});
  client.capabilities().then((perms) => stores.permissions.update(perms)).catch(() => {});
  stores.messages.refresh({ preserveDetached: true, ...messageOpts }).catch(() => {});
  stores.readCursors.refresh().catch(() => {});
  if (stores.channels.activeView() === 'feed') void stores.feed.refresh();
  void stores.decisions.refresh();
  void stores.decisions.refreshPreferences();
  void stores.media.refresh();

  // Only a mounted, visible Chat view reads the active channel; otherwise a
  // tab focus or reconnect would mark a stale channel read while Chat is closed.
  if (activeCh && viewActive() && isDocumentVisible()) {
    client.markRead(activeCh).catch(() => {});
  }
}

export async function initApp(): Promise<void> {
  if (_stores) return;
  if (_initPromise) return _initPromise;

  _initPromise = (async () => {
    const client = getClient();

    // Create permissions outside createRoot for cross-tree reactivity.
    // Don't fetch capabilities here — client isn't connected yet.
    _permissions = createPermissionStore();

    const onDisconnect = () => {
      setConnectionState('disconnected');
      getOutbox().setConnected(false);
      if (_reconnectDebounce) {
        clearTimeout(_reconnectDebounce);
        _reconnectDebounce = null;
      }
      setDisconnected(true);
    };
    const onReconnect = () => {
      setConnectionState('connected');
      // Delay clearing the banner so it doesn't flash during rapid reconnect cycles.
      if (_reconnectDebounce) clearTimeout(_reconnectDebounce);
      _reconnectDebounce = setTimeout(() => {
        setDisconnected(false);
        _reconnectDebounce = null;
      }, 500);
      const outbox = getOutbox();
      outbox.setConnected(true);
      // A queued message the server already has must leave the outbox before history shows it.
      const unconfirmed = outbox.hasUnconfirmed();
      const flushed = outbox.flush();
      refreshAll({
        resetToLatest: true,
        after: unconfirmed ? Promise.race([flushed, new Promise((r) => setTimeout(r, 2000))]) : undefined,
      });
    };

    client.on('disconnect', onDisconnect);
    client.on('reconnect', onReconnect);
    _detachClientListeners = () => {
      client.off?.('disconnect', onDisconnect);
      client.off?.('reconnect', onReconnect);
    };

    await client.connect();
    setConnectionState('connected');

    // Fetch permissions after connect, BEFORE creating stores/rendering.
    try {
      const perms = await client.capabilities();
      _permissions!.update(perms);
    } catch {
      // Non-fatal — UI will show no-permission state.
    }

    createRoot((dispose) => {
      _stores = createStores();
      _dispose = dispose;

      const onResume = () => {
        if (!isDocumentVisible()) return;
        if (connectionState() !== 'connected') return;
        if (Date.now() - _lastRefreshAt < 500) return;
        refreshAll();
      };
      // The message list skipped what arrived while the page was hidden, so this always reloads it.
      // Focus alone keeps the reader's place: they may just be switching between windows.
      const onVisibility = () => {
        if (!isDocumentVisible() || connectionState() !== 'connected') return;
        refreshAll({ resetToLatest: true });
      };

      if (typeof document !== 'undefined') {
        document.addEventListener('visibilitychange', onVisibility);
      }
      if (typeof window !== 'undefined') {
        window.addEventListener('focus', onResume);
        window.addEventListener('online', onResume);
      }
      onCleanup(() => {
        if (typeof document !== 'undefined') {
          document.removeEventListener('visibilitychange', onVisibility);
        }
        if (typeof window !== 'undefined') {
          window.removeEventListener('focus', onResume);
          window.removeEventListener('online', onResume);
        }
      });
    });
    setLoading(false);
  })().catch((err) => {
    _detachClientListeners?.();
    _detachClientListeners = null;
    _initPromise = null;
    throw err;
  });

  return _initPromise;
}

export function getStores() {
  if (!_stores) throw new Error('initApp() must be called before getStores()');
  return _stores;
}

export { connectionState, disconnected, loading, currentUsername, setCurrentUsername };

export function resetStores(): void {
  if (_reconnectDebounce) {
    clearTimeout(_reconnectDebounce);
    _reconnectDebounce = null;
  }
  _detachClientListeners?.();
  _detachClientListeners = null;
  _lastRefreshAt = 0;
  _dispose?.();
  _dispose = null;
  _stores = null;
  _initPromise = null;
  setConnectionState('connecting');
  setDisconnected(false);
  setLoading(true);
  setCurrentUsername('');
  resetSessionIdentity();
  resetSoundListener();
  resetDeepLinkGuard();
  resetCaretMemory();
  resetTeamSections();
  resetOutbox();
}
