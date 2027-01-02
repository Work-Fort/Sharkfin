// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal, onCleanup, onFlush, onSettled, untrack } from 'solid-js';
import type { AnswerInput, AnswerOutcome } from '../lib/question';
import type { Channel, CustomMediaAsset, DM, Handle, NotifyLevel, ReactionSelector, SearchHit } from '@workfort/sharkfin-client';
import '../styles/chat.css';
import { deepLinkKey, isDeepLinkConsumed, markDeepLinkConsumed } from '../lib/deeplink-guard';
import { initApp, getStores, connectionState, disconnected, loading, currentUsername as storeCurrentUsername, setCurrentUsername, enterChatView, leaveChatView } from '../stores';
import { startUIActivity } from '../lib/ui-activity';
import { dmPeerName, userPresenceStatus } from '../lib/dm';
import { buildChannelAliasMap, recentSenderNames, resolveChannelAlias } from '../lib/mentions';
import { parseDeepLink, scopeChatBasePath, scopeCleanUrl, type DeepLinkDetail, type DeepLinkTarget } from '../lib/deeplink';
import { startRolloutMonitor } from '../lib/rollout';
import { listenNavPopState, navEntryFromState, navEntryFromUrl, sameNavEntry, writeNavEntry, type NavEntry } from '../lib/nav-history';
import { loadLastChannel, saveLastChannel } from '../lib/last-channel';
import { acquireSoundListener } from '../lib/sound-listener';
import { restoreDraft } from '../lib/drafts';
import { customMediaMessage, type CustomSend } from '../lib/custom-media';
import { SendBlockedError } from '../stores/uploads';
import { voidEvents } from '../lib/void-events';
import { getClient } from '../client';
import { ChannelHeader } from './channel-header';
import { ChatShapes, LoadingNotice } from './loading-shapes';
import { MessageArea } from './message-area';
import { MessageInfoPanel } from './message-info-panel';
import { ReferencesDialog, type ReferencesTarget } from './references-dialog';
import { LiveDesignPane } from './live-design-pane';
import { TypingIndicator } from './typing-indicator';
import { InputBar } from './input-bar';
import { CommandCardRow } from './command-card';
import { resolveCommand } from '../lib/commands';
import { getCommandStore } from '../stores/commands';
import { OfflineStart } from './pending-messages';
import { connectionProblem } from '../lib/session-identity';
import { OUTBOX_FULL, OutboxFullError, type Outbox } from '../stores/outbox';
import { CreateChannelDialog, type NewChannelOptions } from './create-channel-dialog';
import { InviteDialog } from './invite-dialog';
import { RenameChannelDialog } from './rename-channel-dialog';
import { SetTeamDialog } from './set-team-dialog';
import { MoveChannelDialog } from './move-channel-dialog';
import { ChannelDefaultDialog } from './channel-default-dialog';
import { WakeAgentsDialog } from './wake-agents-dialog';
import { AgentHoldDialog } from './agent-hold-dialog';
import { ChannelVisibilityDialog } from './channel-visibility-dialog';
import { StatsPage } from './stats-page';
import { DecisionsPage } from './decisions-page';
import { StoragePage } from './storage-page';
import { ShareLinkDialog } from './share-link-dialog';
import { QuickSwitcher } from './quick-switcher';
import { SearchDialog } from './search-dialog';
import { rankDms, unreadLookup } from '../lib/channel-rank';
import { channelLabel, channelLabelOf } from '../lib/channel-tree';
import { availableTeams, sortableSiblings, teamChannelOrder } from '../lib/team-sections';
import type { createFeedStore, FeedFilter } from '../stores/feed';

type FeedStore = ReturnType<typeof createFeedStore>;

interface SharkfinChatProps {
  connected: boolean;
  route?: string;
  username?: string;
}

export function SharkfinChat(props: SharkfinChatProps) {
  const [initFailed, setInitFailed] = createSignal(false);
  const [offline, setOffline] = createSignal(false);

  // Mark this view as mounted so the unread store reads the active channel
  // only while Chat is on screen. This runs in the same effect pass as
  // ChatContent's initial deep-link (both write after the first render
  // settles, and the writes land together), so the unread store first sees the
  // view active with the deep-linked channel and a remount never marks a stale
  // channel read.
  onSettled(() => {
    enterChatView();
    const stopActivity = startUIActivity({ send: () => getClient().uiActivity() });
    return () => {
      stopActivity();
      leaveChatView();
    };
  });

  async function start() {
    try {
      await initApp();
      setOffline(false);
      setInitFailed(false);
    } catch {
      const problem = await connectionProblem().catch(() => 'signed-out');
      setOffline(problem === 'offline');
      setInitFailed(problem !== 'offline');
    }
  }

  onSettled(() => {
    void start();
  });

  // Retry when connected flips to true after auth failure.
  createEffect(
    () => props.connected && initFailed(),
    (retry) => {
      if (!retry) return;
      setInitFailed(false);
      void start();
    },
  );

  const queuedNote = () => {
    const outbox = (getStores() as { outbox?: Outbox }).outbox;
    const n = outbox?.items().filter((i) => i.status === 'queued').length ?? 0;
    return n === 0 ? '' : ` ${n === 1 ? '1 message' : `${n} messages`} will be sent then.`;
  };

  /** Nothing of Chat can be shown yet: its stores load, or it still connects. */
  const starting = () => !initFailed() && (loading() ? !offline() : connectionState() === 'connecting');
  /** The page is there, but not yet the channels or the first messages. */
  const contentLoading = () => {
    if (initFailed() || loading() || connectionState() === 'connecting') return false;
    const { channels, messages, permissions } = getStores();
    if ((channels.activeView?.() ?? 'channel') !== 'channel') return false;
    if (channels.loaded?.() === false) return true;
    // The first one is opened in a moment.
    if (!channels.activeChannel()) return channels.channels().length > 0;
    return permissions.can('history') && (messages.loading?.() ?? false) && messages.messages().length === 0;
  };
  /** Chat has shown a page since it was opened: from then on only the messages of a channel load. */
  const started = createMemo<boolean>(
    (was) => Boolean(was) || (!initFailed() && !loading() && connectionState() !== 'connecting' && !contentLoading()),
  );

  return (
    <div class="sf-main" data-started={started() ? '' : undefined}>
      <Show when={initFailed()}>
        <void-banner color="info">
          <void-banner-description>Sign in to use Chat</void-banner-description>
        </void-banner>
      </Show>
      <Show when={offline() && loading()}>
        <OfflineStart retry={start} />
      </Show>
      <Show when={starting()}>
        <ChatShapes />
      </Show>
      <Show when={!started() && (starting() || contentLoading())}>
        <LoadingNotice />
      </Show>
      <Show when={!initFailed() && !loading() && connectionState() !== 'connecting'}>
        <Show when={disconnected()}>
          <void-banner color="warning">
            <void-banner-description>Connection lost. Reconnecting…{queuedNote()}</void-banner-description>
          </void-banner>
        </Show>
        <ChatContent route={props.route} username={props.username} />
      </Show>
    </div>
  );
}

/** A message to jump to: per-channel `seq` (canonical) or legacy global `messageId`. */
type MessageRef = { seq?: number; messageId?: number };
type PendingMessageTarget = { channel: string | null } & MessageRef;

function pendingFor(target: DeepLinkTarget | null, channel: string | null): PendingMessageTarget | null {
  if (target?.seq != null) return { channel, seq: target.seq };
  if (target?.messageId != null) return { channel, messageId: target.messageId };
  return null;
}

function sameRef(a: MessageRef, b: MessageRef): boolean {
  return a.seq === b.seq && a.messageId === b.messageId;
}

function matchesRef(m: { id?: number; seq?: number }, ref: MessageRef): boolean {
  return ref.seq != null ? m.seq === ref.seq : m.id === ref.messageId;
}

function ChatContent(props: { route?: string; username?: string }) {
  const stores = getStores();
  const { channels, messages, users, permissions, uploads } = stores;
  const outbox = (stores as { outbox?: Outbox }).outbox;
  const unreadStore = (stores as {
    unread?: {
      unreads?: () => import('@workfort/sharkfin-client').UnreadCount[];
      entryUnread?: () => { channel: string; count: number } | null;
      markChannelRead?: (ch: string) => void;
      markAllRead?: () => Promise<void>;
    };
  }).unread;
  const activeUsername = () => props.username || storeCurrentUsername?.() || '';
  createEffect(
    () => props.username,
    (username) => {
      if (username) setCurrentUsername?.(username);
    },
  );
  const feed = (stores as { feed?: FeedStore }).feed;
  const feedActive = () => Boolean(feed) && channels.activeView?.() === 'feed';
  const statsActive = () => channels.activeView?.() === 'stats';
  const storageActive = () => channels.activeView?.() === 'storage';
  const decisionsActive = () => Boolean(stores.decisions) && channels.activeView?.() === 'decisions';
  /** A page is shown in place of the conversation. */
  const pageActive = () => feedActive() || statsActive() || storageActive() || decisionsActive();
  const readCursors = () =>
    (stores as { readCursors?: { cursors: () => import('@workfort/sharkfin-client').ReadCursor[] } }).readCursors?.cursors() ?? [];
  /** The parent of the sub-channel being created. It stays set while the dialog closes. */
  const [subChannelParent, setSubChannelParent] = createSignal<Channel | null>(null);
  const [subChannelOpen, setSubChannelOpen] = createSignal(false);
  const [inviteOpen, setInviteOpen] = createSignal(false);
  const [renameOpen, setRenameOpen] = createSignal(false);
  const [teamOpen, setTeamOpen] = createSignal(false);
  const [moveOpen, setMoveOpen] = createSignal(false);
  const [defaultOpen, setDefaultOpen] = createSignal(false);
  const [wakeAgentsOpen, setWakeAgentsOpen] = createSignal(false);
  const [visibilityOpen, setVisibilityOpen] = createSignal(false);
  const [archiveOpen, setArchiveOpen] = createSignal(false);
  const [archiving, setArchiving] = createSignal(false);
  const [switcherOpen, setSwitcherOpen] = createSignal(false);
  const [focusComposerSeq, setFocusComposerSeq] = createSignal(0);
  const [sendScrollSeq, setSendScrollSeq] = createSignal(0);
  const [sendError, setSendError] = createSignal('');
  const [pendingChannelRef, setPendingChannelRef] = createSignal('');
  const [pendingMessageTarget, setPendingMessageTarget] = createSignal<PendingMessageTarget | null>(null);
  // A highlight belongs to one channel, so effect ordering on a channel switch
  // cannot clear the new channel's highlight or leak the old one.
  // `load` tags a highlight shown while that deep-link load is in flight.
  type Highlight = { channel: string; load?: number } & MessageRef;
  const [highlight, setHighlight] = createSignal<Highlight | null>(null);
  // Resolved to the row's global id. A seq target that is not loaded yet maps to
  // 0, which matches no row but still holds the viewport off the live tail. One whose
  // row left the list again (paging keeps a limited number of messages) is over.
  const highlightMessageId = () => {
    const h = highlight();
    if (!h || h.channel !== channels.activeChannel()) return null;
    if (h.seq == null) return h.messageId ?? null;
    return messages.messages().find((m) => m.seq === h.seq)?.id ?? (h.load != null ? 0 : null);
  };
  const [highlightSeq, setHighlightSeq] = createSignal(0);
  const [insertRequest, setInsertRequest] = createSignal<{ text: string; seq: number } | null>(null);
  // Message Info drawer (#sharkfin#3027): id of the message shown, or null when closed.
  const [infoMessageId, setInfoMessageId] = createSignal<number | null>(null);
  const infoMessage = () => {
    const id = infoMessageId();
    if (id == null) return undefined;
    const list = feedActive() ? feed!.messages() : messages.messages();
    return list.find((m) => m.id === id);
  };
  // Whose references are listed (the References dialog), or null when closed.
  const [referencesTarget, setReferencesTarget] = createSignal<ReferencesTarget | null>(null);
  function showReferences(messageId: number) {
    const message = (feedActive() ? feed!.messages() : messages.messages()).find((m) => m.id === messageId);
    if (!message?.seq) return;
    const channel = feedActive() ? message.channel : channels.activeChannel();
    if (channel) setReferencesTarget({ channel, seq: message.seq });
  }
  let stopHighlightCountdown = () => {};
  // The highlight the running countdown will clear.
  let timedHighlight: Highlight | undefined;
  let deepLinkLoadSeq = 0;

  onCleanup(() => stopHighlightCountdown());

  function clearHighlight() {
    stopHighlightCountdown();
    timedHighlight = undefined;
    setHighlight(null);
  }

  function activateHighlight(channel: string, ref: MessageRef) {
    stopHighlightCountdown();
    const next: Highlight = { channel, ...ref };
    timedHighlight = next;
    setHighlight(next);
    setHighlightSeq((n) => n + 1);
    startHighlightCountdown(() => setHighlight((cur) => (cur && sameRef(cur, ref) ? null : cur)));
  }

  /**
   * Clears the highlight 3.5s after the reader can see it. A clicked browser notification jumps
   * while the tab is still hidden (#sharkfin#605): the countdown then waits for the tab to show,
   * and the jump is placed again, as a hidden tab does not settle its layout.
   */
  function startHighlightCountdown(clear: () => void) {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onVisible = () => {
      if (document.hidden) return;
      document.removeEventListener('visibilitychange', onVisible);
      setHighlightSeq((n) => n + 1);
      timer = setTimeout(clear, 3500);
    };
    stopHighlightCountdown = () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
    if (document.hidden) document.addEventListener('visibilitychange', onVisible);
    else timer = setTimeout(clear, 3500);
  }

  createEffect(
    () => [channels.activeChannel(), channels.activeView?.()] as const,
    () => {
      setInfoMessageId(null);
    },
    { defer: true },
  );

  // Leaving the highlighted message's channel drops that highlight and cancels
  // the jump still loading for it. A deep link into the new channel may have
  // set its own highlight (and started its own load) in the same flush, in
  // either effect order, so only the stale highlight and its load are dropped.
  const staleHighlight = createMemo(() => {
    const h = highlight();
    return h != null && h.channel !== channels.activeChannel() ? h : null;
  });
  createEffect(staleHighlight, (stale) => {
    if (!stale) return;
    if (stale.load != null && stale.load === deepLinkLoadSeq) deepLinkLoadSeq++;
    if (timedHighlight === stale) {
      stopHighlightCountdown();
      timedHighlight = undefined;
    }
    setHighlight((cur) => (cur === stale ? null : cur));
  });

  /** Former channel names (lowercase) -> live name, so links to renamed channels keep working. */
  const channelAliases = createMemo(() => buildChannelAliasMap(channels.channels()));

  const resolveChannelRef = (ref: string): string | null => {
    const norm = ref.replace(/^#/, '').trim();
    if (!norm) return null;
    const ch = channels.channels().find((c) => c.uuid === norm || c.name === norm);
    if (ch) return ch.name;
    const dm = channels.dms().find((d) => d.channel === norm);
    if (dm) return dm.channel;
    // A former name of a renamed channel (#old-name, /c/<old-name>/<seq>).
    return resolveChannelAlias(channelAliases(), norm) ?? null;
  };

  /** What applyDeepLink needs from the stores, read where it is called. */
  type DeepLinkContext = { resolved: string | null; active: string };
  const deepLinkContext = (target: DeepLinkTarget | null): DeepLinkContext => ({
    resolved: target?.channel ? resolveChannelRef(target.channel) : null,
    active: channels.activeChannel(),
  });

  // Writes from one synchronous call land together, so the pending target and
  // the active channel always switch in the same flush.
  function applyDeepLink(target: DeepLinkTarget | null, ctx: DeepLinkContext = deepLinkContext(target)) {
    if (!target) return;
    if (target.channel) {
      const resolved = ctx.resolved;
      if (resolved) {
        setPendingChannelRef('');
        setPendingMessageTarget(pendingFor(target, resolved));
        channels.setActiveChannel(resolved);
        return;
      }
      setPendingChannelRef(target.channel);
      setPendingMessageTarget(pendingFor(target, null));
      return;
    }
    const pending = pendingFor(target, ctx.active || null);
    if (pending) setPendingMessageTarget(pending);
  }

  /**
   * Under Scope's chat mount (`/forts/<fort>/chat`), takes a deep link Chat has acted on out of the
   * page URL: Scope keeps that URL clean, and a link left there would be replayed by a full reload
   * (Force Refresh, a rollout) and pull the reader back to an old message (#scope#924). Both the
   * key the link came with and the cleaned one count as consumed, so a remount replays neither.
   * Standalone keeps its own `?channel=` URL sync.
   */
  function stripScopeDeepLink(route: string | undefined) {
    if (typeof window === 'undefined' || typeof window.history?.replaceState !== 'function') return;
    const clean = scopeCleanUrl(window.location);
    if (clean == null) return;
    markDeepLinkConsumed(deepLinkKey(route));
    window.history.replaceState(window.history.state, '', clean);
    markDeepLinkConsumed(deepLinkKey(route));
  }

  const underScope = () => typeof window !== 'undefined' && scopeChatBasePath(window.location.pathname) != null;

  // Browser history (#sharkfin#1684): every place the reader goes (a conversation, a message in
  // one, the Latest feed) is an entry Back/Forward returns to. `navCurrent` is the place the
  // current history entry stands for; the first one rewrites the entry Chat was opened on.
  let navCurrent: NavEntry | null = null;
  let navBaseline: 'none' | 'scheduled' | 'done' = 'none';
  let navBaselineTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(navBaselineTimer));

  function recordNav(entry: NavEntry, mode: 'push' | 'replace') {
    navCurrent = entry;
    if (navBaseline !== 'done') {
      // Past the synchronous mount: Scope strips one-shot params with a replace right after
      // mount() returns, which would clobber an entry written now (#sharkfin#1686).
      if (navBaseline === 'none') {
        navBaseline = 'scheduled';
        navBaselineTimer = setTimeout(() => {
          navBaseline = 'done';
          if (navCurrent) commitNav(navCurrent, 'replace');
        }, 0);
      }
      return;
    }
    commitNav(entry, mode);
  }

  function commitNav(entry: NavEntry, mode: 'push' | 'replace') {
    writeNavEntry(entry, mode);
    // The page URL now names this place: a remount must not replay it as a fresh deep link.
    markDeepLinkConsumed(deepLinkKey(props.route));
  }

  function navEntryFor(target: DeepLinkTarget): NavEntry | null {
    const channel = (target.channel ? resolveChannelRef(target.channel) ?? target.channel : '') ||
      channels.activeChannel();
    if (!channel) return null;
    return {
      view: 'channel',
      channel,
      ...(target.seq != null ? { seq: target.seq } : target.messageId != null ? { messageId: target.messageId } : {}),
    };
  }

  /** Goes where a link points and records it in history (push), or rewrites the current entry. */
  function goToDeepLink(target: DeepLinkTarget | null, mode: 'push' | 'replace') {
    if (!target) return;
    applyDeepLink(target);
    const entry = navEntryFor(target);
    if (entry) recordNav(entry, mode);
    // Under Scope the message part never stays in the page URL (#scope#924).
    stripScopeDeepLink(props.route);
    markDeepLinkConsumed(deepLinkKey(props.route));
  }

  function navigateToDeepLink(target: DeepLinkTarget) {
    goToDeepLink(target, 'push');
  }

  /** Shows a found message. Archived channels are in no list here, so theirs is asked for. */
  async function viewSearchHit(hit: SearchHit): Promise<void> {
    const { channel, seq, id } = hit.message;
    const target: DeepLinkTarget = { channel, ...(seq != null ? { seq } : { messageId: id }) };
    if (!resolveChannelRef(channel)) {
      const all = await getClient().channels({ includeArchived: true }).catch(() => []);
      const archived = all.find((c) => c.uuid === hit.channelUuid && c.archived);
      if (archived) {
        setPendingChannelRef('');
        setPendingMessageTarget(pendingFor(target, archived.name));
        channels.openArchivedChannel?.(archived);
        return;
      }
    }
    navigateToDeepLink(target);
  }

  function openPage(view: 'feed' | 'stats' | 'storage' | 'decisions') {
    if (view === 'stats') channels.openStats?.();
    else if (view === 'storage') channels.openStorage?.();
    else if (view === 'decisions') channels.openDecisions?.();
    else channels.openLatestFeed?.();
  }

  /** Back/Forward landed on `entry`: show it without recording a new entry. */
  function restoreNav(entry: NavEntry) {
    navCurrent = entry;
    if (navBaseline !== 'done') {
      clearTimeout(navBaselineTimer);
      navBaseline = 'done';
    }
    markDeepLinkConsumed(deepLinkKey(props.route));
    if (entry.view !== 'channel') {
      if (entry.view === 'feed' && !feed) return;
      setPendingChannelRef('');
      setPendingMessageTarget(null);
      // Cancel a message jump still loading so it does not finish behind the page.
      deepLinkLoadSeq++;
      openPage(entry.view);
      return;
    }
    if (entry.seq != null || entry.messageId != null) {
      applyDeepLink({ channel: entry.channel, seq: entry.seq, messageId: entry.messageId });
      return;
    }
    // A conversation without a message: its live tail. Drop any jump still loading or shown.
    setPendingChannelRef('');
    setPendingMessageTarget(null);
    deepLinkLoadSeq++;
    clearHighlight();
    const resolved = resolveChannelRef(entry.channel);
    if (!resolved) {
      applyDeepLink({ channel: entry.channel });
      return;
    }
    if (resolved !== channels.activeChannel()) {
      channels.setActiveChannel(resolved);
      return;
    }
    // Same channel, maybe behind the Latest feed or Stats: leave that page, and still return to the live
    // tail if a message jump detached it (the active channel does not change, so nothing reloads).
    if (pageActive()) channels.setActiveChannel(resolved);
    if ((messages as { detachedFromTail?: () => boolean }).detachedFromTail?.()) void messages.jumpToLatest();
    setSendScrollSeq((n) => n + 1);
  }

  const commandStore = getCommandStore();
  onSettled(() => {
    commandStore.setSender((channel, body, metadata) => getClient().sendMessageResult(channel, body, { metadata }));
    return commandStore.watchCommands();
  });
  /** Your unsent messages here. A delivered one goes in the same update that shows the real message. */
  const pendingMessages = createMemo(() => {
    const active = channels.activeChannel();
    const all = outbox?.items() ?? [];
    if (all.length === 0) return all;
    return all.filter(
      (i) =>
        (i.channel === active || resolveChannelRef(i.channel) === active) &&
        !(i.sentId !== undefined && messages.messages().some((m) => m.id === i.sentId)),
    );
  });

  const commandCards = () => commandStore.cardsFor(channels.activeChannel());

  async function handleCommand(name: string, args: string, share: boolean) {
    setSendError('');
    clearHighlight();
    setSendScrollSeq((n) => n + 1);
    const result = await commandStore.runCommand({ channel: channels.activeChannel(), name, args, share });
    setSendScrollSeq((n) => n + 1);
    return result;
  }

  const renderCommandCard = (id: string) => {
    const card = () => commandStore.cards().find((c) => c.id === id);
    const app = (command: string) => resolveCommand(commandStore.commands(), command);
    return (
      <Show when={card()}>
        {(c) => (
          <CommandCardRow
            id={id}
            command={c().command}
            args={c().args}
            serviceIcon={app(c().command)?.serviceIcon}
            serviceLabel={app(c().command)?.serviceLabel}
            at={c().resultAt ?? c().at}
            result={c().result}
            loading={c().loading}
            sharing={c().sharing}
            shareError={c().shareError}
            onRefresh={(args) => void commandStore.refreshCard(id, args)}
            onDismiss={() => commandStore.dismissCard(id)}
            onShare={canSend() ? () => void commandStore.shareCard(id) : undefined}
            onNavigateDeepLink={navigateToDeepLink}
          />
        )}
      </Show>
    );
  };

  function handleInsertReference(ref: string) {
    setInsertRequest((cur) => ({ text: ref, seq: (cur?.seq ?? 0) + 1 }));
  }

  onSettled(() => {
    if (typeof window === 'undefined') return;
    // Explicit host requests always apply, even to an already-seen message. The host may
    // have put the same link in its route or the page URL: a remount must not replay it.
    // Each is a navigation of its own (Back returns to where the reader was), unless the host has
    // already put the link in the page URL itself, i.e. made the history entry for it.
    const onHostDeepLink = (e: Event) => {
      const hostMadeEntry = underScope() && scopeCleanUrl(window.location) != null;
      goToDeepLink(parseDeepLink((e as CustomEvent<DeepLinkDetail>).detail), hostMadeEntry ? 'replace' : 'push');
      queueMicrotask(() => {
        markDeepLinkConsumed(deepLinkKey(props.route));
        stripScopeDeepLink(props.route);
      });
    };
    const onOpenChannel = onHostDeepLink;
    const onDeepLink = onHostDeepLink;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSwitcherOpen((v) => !v);
        return;
      }
      if (e.defaultPrevented) return;
      const modalOpen =
        switcherOpen() ||
        inviteOpen() ||
        renameOpen() ||
        visibilityOpen() ||
        defaultOpen() ||
        archiveOpen() ||
        Boolean(document.querySelector('void-dialog[open], void-drawer[open], dialog[open]'));
      if (modalOpen) return;

      if (e.altKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
        // Same order as the sidebar, without its Mentions section, which only repeats channels.
        const unreads = unreadLookup(unreadStore?.unreads?.() ?? []);
        const navOrder = [
          ...teamChannelOrder(channels.channels(), channels.myTeams?.(), stores.sidebarOrder?.childOrder).map((c) => c.name),
          ...rankDms(channels.dms(), unreads, activeUsername()).map((d) => d.channel),
        ];
        if (navOrder.length === 0) return;
        e.preventDefault();
        const curIdx = navOrder.indexOf(channels.activeChannel());
        const delta = e.key === 'ArrowDown' ? 1 : -1;
        const nextIdx = curIdx < 0 ? 0 : (curIdx + delta + navOrder.length) % navOrder.length;
        channels.setActiveChannel(navOrder[nextIdx]);
        return;
      }

      if (e.key === 'Escape' && e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey) {
        // Slack-style Shift+Escape: mark all channels and DMs read.
        if (e.repeat || e.isComposing) return;
        if (infoMessageId() != null) return;
        if (document.querySelector('void-compose-input[open], void-popover[open], void-menu[open], void-dropdown-menu[open]')) {
          return;
        }
        e.preventDefault();
        void unreadStore?.markAllRead?.();
        return;
      }

      if (e.key === 'Escape') {
        if (infoMessageId() != null) {
          e.preventDefault();
          setInfoMessageId(null);
          return;
        }
        if (document.querySelector('void-compose-input[open], void-popover[open], void-menu[open], void-dropdown-menu[open], void-hover-card[open]')) {
          return;
        }
        // The Latest feed and Stats are read-only: Escape there must not mark a hidden channel read.
        const active = pageActive() ? '' : channels.activeChannel();
        if (active) {
          unreadStore?.markChannelRead?.(active);
          setFocusComposerSeq((n) => n + 1);
        }
      }
    };
    window.addEventListener('workfort:open-channel', onOpenChannel);
    window.addEventListener('workfort:deep-link', onDeepLink);
    window.addEventListener('keydown', onKeyDown, true);
    const stopNavPopState = listenNavPopState(restoreNav);

    const releaseSound = acquireSoundListener();
    const stopRollout = startRolloutMonitor(getClient());

    return () => {
      window.removeEventListener('workfort:open-channel', onOpenChannel);
      window.removeEventListener('workfort:deep-link', onDeepLink);
      window.removeEventListener('keydown', onKeyDown, true);
      stopNavPopState();
      releaseSound();
      stopRollout();
    };
  });

  createEffect(
    () => channels.activeChannel(),
    () => {
      setSendError('');
    },
  );

  const waiting = createMemo(() => outbox?.items().filter((i) => i.sentId === undefined) ?? []);
  /** A new message in this channel needn't wait. */
  const sendsAtOnce = createMemo(
    () => connectionState() === 'connected' && !waiting().some((i) => i.channel === channels.activeChannel() && i.status !== 'failed'),
  );
  /** What the outbox refused last can never wait, only be sent at once. */
  let tooLarge = false;
  /** There is room again for what the outbox refused: its message has nothing more to say. */
  const clearOutboxFull = () => setSendError((text) => (text === OUTBOX_FULL ? '' : text));
  createEffect(sendsAtOnce, (yes) => void (yes && clearOutboxFull()), { defer: true });
  createEffect(
    () => waiting().length,
    (count, before) => void (before !== undefined && count < before && !tooLarge && clearOutboxFull()),
  );

  createEffect(
    () => {
      const pending = pendingChannelRef();
      return {
        chs: channels.channels(),
        resolved: pending ? resolveChannelRef(pending) : null,
        active: channels.activeChannel(),
        page: pageActive(),
      };
    },
    ({ chs, resolved, active, page }) => {
      if (resolved) {
        setPendingChannelRef('');
        setPendingMessageTarget((cur) => (cur ? { ...cur, channel: resolved } : null));
        channels.setActiveChannel(resolved);
        return;
      }
      if (chs.length > 0 && !active && !page) {
        // Under Scope, a page URL without ?channel= reopens the conversation last open here.
        const last = underScope() ? loadLastChannel() : null;
        const reopened = last ? resolveChannelRef(last) : null;
        const joined = chs.find(c => c.member);
        channels.setActiveChannel(reopened ?? (joined ?? chs[0]).name);
      }
    },
  );

  // The initial route (falling back to the page URL) is applied on the first
  // run, later routes on change. Effects apply in creation order, so this is
  // created after the channel auto-select effect above: in the first effect
  // pass the deep-linked channel is written last and wins over the fallback
  // selection. Writing here rather than during setup (a write in an owned
  // scope) still lands in the same flush as SharkfinChat's enterChatView, so a
  // remount on channel B never marks the previously active channel A read.
  // The compute also resolves the target against the channel list; a rerun
  // for a channel-list change alone (same route) is ignored.
  //
  // The initial deep link already acted on is remembered across remounts (the
  // host can remount Chat with its route or the page URL still holding it), so a
  // remount keeps the reader's current channel instead of replaying the old link
  // and re-highlighting a message they have seen (#sharkfin#1564, #sharkfin#1565).
  let appliedRoute: { route: string | undefined } | null = null;
  createEffect(
    () => {
      const route = props.route;
      const initial = !appliedRoute;
      const href = typeof window !== 'undefined' ? window.location.href : undefined;
      const target = initial
        ? parseDeepLink({ serviceRoute: route, rawRoute: href })
        : (route ? parseDeepLink(route) : null);
      const linked = initial && !target && typeof window !== 'undefined' ? navEntryFromUrl(window.location)?.view : undefined;
      const pageLink = linked === 'stats' || linked === 'storage' || linked === 'decisions' || (linked === 'feed' && feed) ? linked : undefined;
      return { route, initial, key: deepLinkKey(route, href ?? ''), target, ctx: deepLinkContext(target), pageLink };
    },
    ({ route, initial, key, target, ctx, pageLink }) => {
      if (appliedRoute && appliedRoute.route === route) return;
      appliedRoute = { route };
      if (!(initial && isDeepLinkConsumed(key))) {
        markDeepLinkConsumed(key);
        if (pageLink) {
          openPage(pageLink);
        } else {
          applyDeepLink(target, ctx);
          // The entry the reader arrived on (initial) or the host made (a route change).
          const entry = target ? navEntryFor(target) : null;
          if (entry) recordNav(entry, 'replace');
        }
      }
      // Applied (or already seen): under Scope it must not stay in the page URL.
      stripScopeDeepLink(route);
    },
  );

  // Under Scope, a reader's own channel switch leaves no stale ?channel=&seq= / ?message_id= in
  // the page URL, whoever put it there: a full reload would pull them back to it (#scope#924).
  createEffect(
    () => channels.activeChannel(),
    (active) => {
      if (!underScope()) return;
      stripScopeDeepLink(untrack(() => props.route));
      if (active) {
        const ch = untrack(() => channels.channels().find((c) => c.name === active));
        saveLastChannel(ch?.uuid || active);
      }
    },
    { defer: true },
  );

  // A conversation, the Latest feed or Stats the reader opens (sidebar, quick switcher, Alt+arrows,
  // a DM) is a new history entry. Places already recorded (a link, Back/Forward) match
  // navCurrent and are skipped; a channel renamed or removed under the reader rewrites the entry.
  createEffect(
    (): NavEntry =>
      feedActive() ? { view: 'feed' } : statsActive() ? { view: 'stats' } : storageActive() ? { view: 'storage' } : decisionsActive() ? { view: 'decisions' } : { view: 'channel', channel: channels.activeChannel() },
    (place) => {
      if (place.view === 'channel' && !place.channel) return;
      const cur = navCurrent;
      if (cur && cur.view === place.view && (place.view !== 'channel' || (cur.view === 'channel' && cur.channel === place.channel))) return;
      if (place.view !== 'channel') {
        recordNav(place, cur ? 'push' : 'replace');
        return;
      }
      if (cur?.view === 'channel') {
        const curResolved = resolveChannelRef(cur.channel);
        const curGone = !curResolved;
        if (curResolved === place.channel || curGone) {
          // A link waiting for its channel (keep its message) or a renamed/removed channel.
          recordNav(curResolved === place.channel ? { ...cur, channel: place.channel } : { view: 'channel', channel: place.channel }, 'replace');
          return;
        }
      }
      let entry: NavEntry = { view: 'channel', channel: place.channel };
      if (!cur && typeof window !== 'undefined') {
        // A remount on an entry Chat recorded earlier keeps its message for Back/Forward.
        const kept = navEntryFromState(window.history.state);
        if (kept?.view === 'channel' && kept.channel === place.channel) entry = kept;
      }
      if (sameNavEntry(cur, entry)) return;
      recordNav(entry, cur ? 'push' : 'replace');
    },
  );

  // A channel the reader picks while a deep link still waits for its channel or
  // its message wins: the old link must not fire later and pull them back.
  let prevActiveForPending: string | undefined;
  createEffect(
    () => ({
      active: channels.activeChannel(),
      pendingCh: pendingChannelRef(),
      pending: pendingMessageTarget(),
    }),
    ({ active, pendingCh, pending }) => {
      const prev = prevActiveForPending;
      prevActiveForPending = active;
      if (!prev || prev === active) return;
      if (pendingCh) {
        if (resolveChannelRef(pendingCh) === active) return;
        setPendingChannelRef('');
        setPendingMessageTarget(null);
        return;
      }
      if (pending && pending.channel != null && pending.channel !== active) setPendingMessageTarget(null);
    },
  );

  // Resolve pending message deep-link once target channel is active.
  // On the run that sees a channel switch, the message store resets its list in
  // the same flush, so messages() may still read the previous channel's rows
  // (reads lag writes, and per-channel seqs collide across channels). Only
  // trust the loaded list once this effect has already seen the active channel.
  let lastSeenActive: string | undefined;
  createEffect(
    () => ({
      active: channels.activeChannel(),
      pendingCh: pendingChannelRef(),
      pending: pendingMessageTarget(),
      list: messages.messages(),
    }),
    ({ active, pendingCh, pending, list }) => {
      const listIsActive = lastSeenActive === undefined || lastSeenActive === active;
      lastSeenActive = active;
      if (!active || pendingCh || !pending) return;
      if (pending.channel != null && pending.channel !== active) return;

      const ref: MessageRef = pending.seq != null ? { seq: pending.seq } : { messageId: pending.messageId };
      setPendingMessageTarget(null);
      const loadSeq = ++deepLinkLoadSeq;

      if (listIsActive && list.some((m) => matchesRef(m, ref))) {
        messages.noteJump?.();
        activateHighlight(active, ref);
        return;
      }

      const loader = (messages as {
        loadAroundMessage?: (target: MessageRef) => Promise<boolean | void>;
      }).loadAroundMessage;
      if (loader) {
        // Suppress auto-scroll-to-bottom immediately while history around the
        // target loads, then start the 3.5s highlight timer once it is loaded.
        stopHighlightCountdown();
        setHighlight({ channel: active, ...ref, load: loadSeq });
        const dropPendingHighlight = () =>
          setHighlight((cur) => (cur && cur.channel === active && sameRef(cur, ref) ? null : cur));
        // Start the load once this flush has committed. On a channel switch the
        // message store resets its list in this same flush, but reads lag
        // writes: called from here, loadAroundMessage could still see the
        // previous channel's rows and take a colliding seq there for the
        // target. After the flush it sees the reset list (whichever of the
        // store's channel effect or this effect ran first), and its fetchSeq
        // bump supersedes the store's tail fetch for the switch (#sharkfin#3294).
        onFlush(() => {
          if (loadSeq !== deepLinkLoadSeq || channels.activeChannel() !== active) {
            dropPendingHighlight();
            return;
          }
          void loader(ref).then((loaded) => {
            if (loadSeq !== deepLinkLoadSeq || channels.activeChannel() !== active) return;
            if (loaded === false) {
              dropPendingHighlight();
              return;
            }
            activateHighlight(active, ref);
          });
        });
      } else {
        activateHighlight(active, ref);
      }
    },
  );

  const archivedPreviewObj = () => (channels as { archivedPreview?: () => import('@workfort/sharkfin-client').Channel | null }).archivedPreview?.() ?? null;
  const activeChannelObj = () =>
    channels.channels().find(c => c.name === channels.activeChannel()) ??
    (archivedPreviewObj()?.name === channels.activeChannel() ? archivedPreviewObj() ?? undefined : undefined);
  /** Teams to choose from; none for a sub-channel, which always has its parent's team. */
  const teamChoices = createMemo(() => {
    const ch = activeChannelObj();
    return ch && !ch.parentName ? availableTeams(channels.channels(), channels.myTeams?.()) : [];
  });
  const hasSubChannels = createMemo(() => channels.channels().some((c) => c.parentName === channels.activeChannel()));
  /** The active sub-channel among those it can be sorted with; empty when it can't be. */
  const siblings = createMemo(() => {
    const ch = activeChannelObj();
    if (!ch || !stores.sidebarOrder) return [];
    const state = { unreads: unreadLookup(unreadStore?.unreads?.() ?? []), active: ch.name };
    return sortableSiblings(channels.channels(), ch, state, stores.sidebarOrder.childOrder);
  });
  /** Moves the active sub-channel past the sibling before or after it; undefined when there is none. */
  const siblingMove = (step: -1 | 1) => {
    const ch = activeChannelObj();
    const target = ch && siblings()[siblings().indexOf(ch) + step]?.uuid;
    if (!target) return undefined;
    return () => void stores.sidebarOrder.move(ch.parentUuid!, ch.uuid!, target, step < 0 ? 'before' : 'after');
  };
  const orderReset = () => {
    const parent = siblings()[0]?.parentUuid;
    if (!parent || stores.sidebarOrder.childOrder(parent).length === 0) return undefined;
    return () => void stores.sidebarOrder.reset(parent);
  };
  const isArchivedChannel = createMemo(() => Boolean(activeChannelObj()?.archived));
  const activeDMObj = () => channels.dms().find((d) => d.channel === channels.activeChannel());
  const isActiveDM = createMemo(() => Boolean(activeDMObj()));
  const activeDMPeer = createMemo(() => {
    const dm = activeDMObj();
    return dm ? dmPeerName(dm, activeUsername()) : '';
  });
  const activeDMPresence = createMemo(() => {
    const peer = activeDMPeer();
    if (!peer) return undefined;
    return userPresenceStatus(users.users().find((u) => u.username === peer));
  });
  // Role handles (@sharkfin etc.) for autocomplete and mention highlighting.
  // Use the first-class handle store when available (refreshed on handle.changed,
  // reconnect, and focus/visibility), falling back to a local signal for minimal mocks.
  const storeHandles = (stores as { handles?: { handles: () => Handle[]; refresh?: () => Promise<void> } }).handles;
  const [fallbackHandles, setFallbackHandles] = createSignal<Handle[]>([]);
  if (!storeHandles) {
    const refreshFallbackHandles = () => {
      const client = getClient() as { listHandles?: (all?: boolean) => Promise<Handle[]> };
      client.listHandles?.(true).then(setFallbackHandles).catch(() => {});
    };
    refreshFallbackHandles();
    const client = getClient() as {
      on?: (ev: string, fn: () => void) => void;
      off?: (ev: string, fn: () => void) => void;
    };
    client.on?.('handle.changed', refreshFallbackHandles);
    client.on?.('reconnect', refreshFallbackHandles);
    onCleanup(() => {
      client.off?.('handle.changed', refreshFallbackHandles);
      client.off?.('reconnect', refreshFallbackHandles);
    });
  }
  const handles = () => (storeHandles ? storeHandles.handles() : fallbackHandles());
  const handlesBySlug = createMemo(() => {
    const map = new Map<string, Handle>();
    for (const h of handles()) {
      if (h.mode === 'exclusive') map.set(h.slug, h);
    }
    return map;
  });
  const recentSenders = createMemo(() => recentSenderNames(messages.messages(), activeUsername()));
  const knownUsers = createMemo(
    () => new Set([...users.users().map((u) => u.username), ...handles().map((h) => h.slug)]),
  );
  const usersByName = createMemo(() => new Map(users.users().map((u) => [u.username, u])));
  const knownChannels = createMemo(() => new Set(channels.channels().map((c) => c.name)));
  const channelLabels = createMemo(() => new Map(channels.channels().map((c) => [c.name, channelLabel(c)])));
  const activeLabel = () => {
    const ch = activeChannelObj();
    return ch ? channelLabel(ch) : channels.activeChannel();
  };
  const canHistory = createMemo(() => permissions.can('history'));
  const canSend = createMemo(() => permissions.can('send_message'));
  const canJoin = createMemo(() => permissions.can('join_channel'));
  const canReact = createMemo(() => !isArchivedChannel() && canSend() && (isActiveDM() || Boolean(activeChannelObj()?.member)));
  const [joining, setJoining] = createSignal(false);
  const [notifySaving, setNotifySaving] = createSignal(false);

  const hasMoreHistory = () =>
    (messages as { hasMore?: () => boolean }).hasMore?.() ?? false;
  const loadingOlderHistory = () =>
    (messages as { loadingOlder?: () => boolean }).loadingOlder?.() ?? false;
  const loadOlderHistory = () =>
    (messages as { loadOlder?: () => Promise<boolean> }).loadOlder;

  /** Changes the open conversation's notification settings; false when they were not saved. */
  async function saveNotify(level?: NotifyLevel, critical?: boolean): Promise<boolean> {
    const ch = channels.activeChannel();
    if (!ch || notifySaving()) return false;
    setNotifySaving(true);
    try {
      const res = await getClient().setChannelNotify(ch, level, { notifyCritical: critical });
      const nextLevel = res?.notifyLevel ?? level;
      const apply = <T extends Channel | DM>(c: T): T => ({
        ...c,
        notifyLevel: nextLevel ?? c.notifyLevel,
        notifyCritical: res?.notifyCritical ?? critical ?? c.notifyCritical,
      });
      channels.setChannels?.((prev) =>
        prev.map((c) => (c.name === ch ? { ...apply(c), member: nextLevel !== 'none' ? true : c.member } : c)),
      );
      channels.setDms?.((prev) => prev.map((d) => (d.channel === ch ? apply(d) : d)));
      return true;
    } catch {
      return false;
    } finally {
      setNotifySaving(false);
    }
  }

  async function handleJoin() {
    const ch = channels.activeChannel();
    if (!ch || joining()) return;
    setJoining(true);
    try {
      const client = getClient();
      await client.joinChannel(ch);
      await channels.refreshChannels();
      client.markRead(ch).catch(() => {});
    } catch {
      // Non-fatal — banner remains available to retry.
    } finally {
      setJoining(false);
    }
  }

  async function handleInvite(channel: string, username: string) {
    setInviteOpen(false);
    await getClient().inviteToChannel(channel, username);
  }

  async function handleRename(newName: string) {
    const oldName = channels.activeChannel();
    const uuid = activeChannelObj()?.uuid;
    const ref = uuid || oldName;
    if (!ref) return;
    await getClient().renameChannel(ref, newName);
    channels.setChannels?.((prev) =>
      prev.map((ch) =>
        (uuid && ch.uuid === uuid) || ch.name === oldName ? { ...ch, name: newName } : ch,
      ),
    );
    if (channels.activeChannel() === oldName) {
      channels.setActiveChannel(newName);
    }
    setRenameOpen(false);
  }

  async function handleDisplayName(displayName: string) {
    const ref = activeChannelObj()?.uuid || channels.activeChannel();
    if (!ref) return;
    // The channel.updated event refreshes the list, here and in other sessions.
    await getClient().setChannelDisplayName(ref, displayName);
  }

  async function handleSetTeam(slug: string) {
    const ref = activeChannelObj()?.uuid || channels.activeChannel();
    if (!ref) return;
    // The channel.updated event refreshes the list, here and in other sessions.
    await getClient().setChannelTeam(ref, slug);
    setTeamOpen(false);
  }

  function openNewSubChannel() {
    setSubChannelParent(activeChannelObj() ?? null);
    setSubChannelOpen(true);
  }

  // Rejects when the server refuses: the dialog stays open and says why.
  async function handleCreateSubChannel(name: string, isPublic: boolean, opts: NewChannelOptions) {
    const created = await getClient().createChannel(name, isPublic, opts);
    setSubChannelOpen(false);
    channels.refreshChannels().catch(() => {});
    channels.setActiveChannel(created?.name || name);
  }

  async function handleMove(parent: string) {
    const ref = activeChannelObj()?.uuid || channels.activeChannel();
    if (!ref) return;
    // The channel.updated event refreshes the list, here and in other sessions.
    await getClient().moveChannel(ref, parent);
    setMoveOpen(false);
  }

  // The channel.aliases event updates the list of aliases, here and in other sessions.
  async function handleAddAlias(alias: string) {
    const ref = activeChannelObj()?.uuid || channels.activeChannel();
    if (ref) await getClient().addChannelAlias(ref, alias);
  }

  async function handleVisibility(isPublic: boolean) {
    const cur = channels.activeChannel();
    const ref = activeChannelObj()?.uuid || cur;
    if (!ref) return;
    // The channel.updated event refreshes the list, here and in other sessions.
    await getClient().setChannelPublic(ref, isPublic);
    setVisibilityOpen(false);
  }

  async function handleDefault(isDefault: boolean) {
    const ref = activeChannelObj()?.uuid || channels.activeChannel();
    if (!ref) return;
    // The channel.updated event refreshes the list, here and in other sessions.
    await getClient().setChannelDefault(ref, isDefault);
    setDefaultOpen(false);
  }

  async function handleArchiveConfirm() {
    const cur = channels.activeChannel();
    const uuid = activeChannelObj()?.uuid;
    const ref = uuid || cur;
    if (!ref || archiving()) return;
    setArchiving(true);
    try {
      await getClient().archiveChannel(ref);
      channels.setChannels?.((prev) =>
        prev.filter((ch) => !((uuid && ch.uuid === uuid) || ch.name === cur)),
      );
      setArchiveOpen(false);
    } catch {
      // Non-fatal; keep dialog open so admin can cancel or retry.
    } finally {
      setArchiving(false);
    }
  }

  async function handleUnarchive() {
    const cur = channels.activeChannel();
    const uuid = activeChannelObj()?.uuid;
    const ref = uuid || cur;
    if (!ref || archiving()) return;
    setArchiving(true);
    try {
      await getClient().unarchiveChannel(ref);
      await channels.refreshChannels();
      channels.setActiveChannel(cur);
    } catch {
      // Non-fatal.
    } finally {
      setArchiving(false);
    }
  }

  async function handleSend(body: string, custom?: CustomSend) {
    setSendError('');
    clearHighlight();
    setSendScrollSeq((n) => n + 1);
    // Fixed now: the user may switch channel while this is in flight.
    const channel = channels.activeChannel();
    const hasFiles = (uploads.items?.(channel).length ?? 0) > 0;
    if (outbox && hasFiles && connectionState() !== 'connected') {
      restoreDraft(channel, body, custom?.customEmojiSpans);
      setSendError("You're offline, and messages with files can't wait to be sent. Your text and files are still here: send them once you're connected.");
      return;
    }
    try {
      const args = [channel, body, ...(custom ? [custom] : [])] as const;
      if (outbox && !hasFiles) await outbox.send(...args);
      else await uploads.send(...args);
      setSendScrollSeq((n) => n + 1);
    } catch (err) {
      restoreDraft(channel, body, custom?.customEmojiSpans);
      showSendFailure(err);
    }
  }

  function showSendFailure(err: unknown): void {
    tooLarge = err instanceof OutboxFullError && err.tooLarge;
    setSendError(
      err instanceof SendBlockedError || err instanceof OutboxFullError
        ? err.message
        : customMediaMessage(err) ?? 'Message could not be sent. Please check your connection and try again.',
    );
  }

  /** A sticker is a message of its own: text and files in the message box stay there. */
  async function handleSendSticker(sticker: CustomMediaAsset) {
    setSendError('');
    clearHighlight();
    setSendScrollSeq((n) => n + 1);
    const channel = channels.activeChannel();
    const body = `:${sticker.name}:`;
    const custom = { stickerId: sticker.id };
    try {
      if (outbox) await outbox.send(channel, body, custom);
      else await messages.sendMessage(body, { channel, ...custom });
      setSendScrollSeq((n) => n + 1);
    } catch (err) {
      showSendFailure(err);
    }
  }

  const feedMessages = () => feed?.messages() ?? [];
  /** The live design beside the conversation. */
  const shownDesign = () => (canHistory() ? stores.liveDesigns?.shown() : undefined);

  return (
    <>
      <Show when={statsActive()}>
        <Show
          when={canHistory()}
          fallback={
            <div class="sf-messages sf-messages--center sf-muted">You don't have permission to view message statistics.</div>
          }
        >
          <StatsPage
            channelLabel={(name) => channelLabelOf(channels.channels(), name)}
            onSelectChannel={(ch) => channels.setActiveChannel(ch)}
          />
        </Show>
      </Show>
      <Show when={storageActive()}>
        <Show
          when={canHistory()}
          fallback={<div class="sf-messages sf-messages--center sf-muted">You don't have permission to view storage.</div>}
        >
          <StoragePage
            channels={channels.channels()}
            dms={channels.dms()}
            onSelectChannel={(ch) => channels.setActiveChannel(ch)}
            onRemoved={() => {
              // What is loaded already still shows the files.
              void messages.refresh?.()?.catch(() => {});
              void feed?.refresh?.()?.catch(() => {});
            }}
          />
        </Show>
      </Show>
      <Show when={decisionsActive()}>
        <Show
          when={canHistory()}
          fallback={<div class="sf-messages sf-messages--center sf-muted">You don't have permission to view message history.</div>}
        >
          <DecisionsPage
            store={stores.decisions}
            channels={channels.channels()}
            dms={channels.dms()}
            currentUsername={activeUsername()}
            currentUserType={usersByName().get(activeUsername())?.type}
            usersByName={usersByName()}
            refreshLink={stores.attachmentLinks?.refresh}
            onNavigateDeepLink={navigateToDeepLink}
          />
        </Show>
      </Show>
      <Show when={feedActive()} fallback={
      <Show when={!statsActive() && !storageActive() && !decisionsActive()}>
      <Show
        when={channels.activeChannel()}
        fallback={
          <Show when={channels.loaded?.() !== false} fallback={<ChatShapes />}>
            <div class="sf-messages sf-messages--center">
              <void-empty>
                <h3>No channels yet</h3>
                <p>Create one with the + button in the sidebar.</p>
              </void-empty>
            </div>
          </Show>
        }
      >
        <div class="sf-channel-view" data-design={shownDesign() ? '' : undefined}>
          <div class="sf-channel-view__head">
            <ChannelHeader
              name={channels.activeChannel()}
              displayName={isActiveDM() ? activeDMPeer() : activeLabel()}
              presenceStatus={isActiveDM() ? activeDMPresence() : undefined}
              isPublic={activeChannelObj()?.public ?? true}
              isDM={isActiveDM()}
              archived={isArchivedChannel()}
              starred={Boolean((activeDMObj() ?? activeChannelObj())?.starred)}
              onToggleStar={(starred) =>
                void channels.setChannelStarred(channels.activeChannel(), starred).catch(() => {})
              }
              notifyLevel={(activeDMObj() ?? activeChannelObj())?.notifyLevel}
              notifyCritical={(activeDMObj() ?? activeChannelObj())?.notifyCritical}
              onNotifyChange={isActiveDM() ? undefined : (level) => saveNotify(level)}
              onCriticalChange={(critical) => saveNotify(undefined, critical)}
              onNewSubChannel={activeChannelObj() && !activeChannelObj()?.parentName ? openNewSubChannel : undefined}
              onMoveUp={siblingMove(-1)}
              onMoveDown={siblingMove(1)}
              onResetOrder={orderReset()}
              onInvite={() => setInviteOpen(true)}
              onRename={() => setRenameOpen(true)}
              onSetTeam={teamChoices().length > 0 ? () => setTeamOpen(true) : undefined}
              onMove={hasSubChannels() ? undefined : () => setMoveOpen(true)}
              onChangeVisibility={() => setVisibilityOpen(true)}
              isDefault={Boolean(activeChannelObj()?.default)}
              onChangeDefault={() => setDefaultOpen(true)}
              onWakeAgents={() => setWakeAgentsOpen(true)}
              onArchive={() => setArchiveOpen(true)}
              onUnarchive={() => void handleUnarchive()}
              can={permissions.can}
            />
          </div>
          <div class="sf-chat-body">
            <div class="sf-chat-col">
              <Show
                when={canHistory()}
                fallback={
                  <div class="sf-messages sf-messages--center sf-muted">
                    You don't have permission to view message history.
                  </div>
                }
              >
                <MessageArea
                  channel={channels.activeChannel()}
                  isDM={isActiveDM()}
                  messages={messages.messages()}
                  loading={messages.loading?.()}
                  unreadableMentions={messages.unreadableMentions?.()}
                  ephemeral={commandCards()}
                  renderEphemeral={renderCommandCard}
                  pending={pendingMessages()}
                  onCancelPending={outbox?.cancel}
                  onRetryPending={outbox?.retry}
                  knownUsers={knownUsers()}
                  usersByName={usersByName()}
                  handlesBySlug={handlesBySlug()}
                  agentControl={stores.holds}
                  knownChannels={knownChannels()}
                  channelAliases={channelAliases()}
                  onSelectChannel={(ch) => channels.setActiveChannel(ch)}
                  onNavigateDeepLink={navigateToDeepLink}
                  onShowInfo={(id) => setInfoMessageId((cur) => (cur === id ? null : id))}
                  infoMessageId={infoMessageId()}
                  onShowReferences={showReferences}
                  onInsertReference={
                    !isArchivedChannel() && canSend() && (isActiveDM() || activeChannelObj()?.member)
                      ? handleInsertReference
                      : undefined
                  }
                  onRemovePreviews={messages.removeLinkPreviews && ((id) => void messages.removeLinkPreviews(id))}
                  canReact={canReact()}
                  customMedia={stores.customMedia}
                  onToggleReaction={(messageId, emoji) =>
                    void (messages as { toggleReaction?: (id: number, emoji: ReactionSelector) => Promise<void> }).toggleReaction?.(messageId, emoji)
                  }
                  onAnswer={(messages as { answerQuestion?: (messageId: number, answer: AnswerInput) => Promise<AnswerOutcome> }).answerQuestion}
                  onToggleChecklist={(messages as { toggleChecklist?: (messageId: number, itemId: string, checked: boolean) => Promise<unknown> }).toggleChecklist}
                  currentUserType={usersByName().get(activeUsername())?.type}
                  refreshLink={stores.attachmentLinks?.refresh}
                  shares={stores.attachmentShares}
                  liveDesigns={stores.liveDesigns}
                  readCursors={readCursors()}
                  currentUsername={activeUsername()}
                  highlightMessageId={highlightMessageId()}
                  highlightSeq={highlightSeq()}
                  detachedFromTail={(messages as { detachedFromTail?: () => boolean }).detachedFromTail?.() ?? false}
                  scrollToBottomTrigger={sendScrollSeq() + (messages.latestSnapSeq?.() ?? 0)}
                  hasMore={hasMoreHistory()}
                  loadingOlder={loadingOlderHistory()}
                  onLoadOlder={loadOlderHistory()}
                  loadingNewer={messages.loadingNewer?.() ?? false}
                  onLoadNewer={messages.loadNewer}
                  unreadCountOnEntry={
                    unreadStore?.entryUnread?.()?.channel === channels.activeChannel()
                      ? unreadStore.entryUnread()?.count
                      : 0
                  }
                  onJumpToLatest={() => {
                    const active = channels.activeChannel();
                    const isDetached = (messages as { detachedFromTail?: () => boolean }).detachedFromTail?.();
                    // Cancel a message jump still loading so it does not take the reader away again.
                    deepLinkLoadSeq++;
                    clearHighlight();
                    if (isDetached) void messages.jumpToLatest();
                    if (active) unreadStore?.markChannelRead?.(active);
                  }}
                />
              </Show>
              <TypingIndicator typingUsers={[]} />
              <Show
                when={!isArchivedChannel() && canSend() && (isActiveDM() || activeChannelObj()?.member)}
                fallback={
                  <Show
                    when={isArchivedChannel()}
                    fallback={
                      <Show
                        when={activeChannelObj()?.member === false}
                        fallback={
                          <div class="sf-typing sf-muted">
                            You don't have permission to send messages.
                          </div>
                        }
                      >
                        <div class="sf-join-bar">
                          <span class="sf-muted">You're previewing #{channels.activeChannel()}.</span>
                          <void-spacer />
                          <Show when={canJoin()}>
                            <void-button
                              variant="filled"
                              size="sm"
                              disabled={joining() || undefined}
                              ref={voidEvents('void-button', { 'void-click': () => void handleJoin() })}
                            >
                              {joining() ? 'Joining…' : 'Join channel'}
                            </void-button>
                          </Show>
                        </div>
                      </Show>
                    }
                  >
                    <div class="sf-join-bar">
                      <span class="sf-muted">#{channels.activeChannel()} is archived and read-only.</span>
                      <void-spacer />
                      <Show when={permissions.can('archive_channel')}>
                        <void-button
                          variant="outline"
                          size="sm"
                          disabled={archiving() || undefined}
                          ref={voidEvents('void-button', { 'void-click': () => void handleUnarchive() })}
                        >
                          {archiving() ? 'Unarchiving…' : 'Unarchive channel'}
                        </void-button>
                      </Show>
                    </div>
                  </Show>
                }
              >
                <Show when={sendError()}>
                  <void-alert class="sf-send-error" color="error">
                    <void-alert-description>{sendError()}</void-alert-description>
                    <void-alert-actions>
                      <void-button variant="outline" ref={voidEvents('void-button', { 'void-click': () => setSendError('') })}>
                        Dismiss
                      </void-button>
                    </void-alert-actions>
                  </void-alert>
                </Show>
                <InputBar
                  channel={channels.activeChannel()}
                  parentChannel={activeChannelObj()?.parentName}
                  teamSlug={activeChannelObj()?.team?.slug}
                  recentSenders={recentSenders()}
                  displayTarget={isActiveDM() ? `@${activeDMPeer()}` : `#${activeLabel()}`}
                  isDM={isActiveDM()}
                  focusTrigger={focusComposerSeq()}
                  insertRequest={insertRequest()}
                  onSend={(body, custom) => void handleSend(body, custom)}
                  onSendSticker={(sticker) => void handleSendSticker(sticker)}
                  customMedia={stores.customMedia}
                  commands={commandStore.commands()}
                  onCommand={handleCommand}
                  completeCommand={commandStore.complete}
                  users={users.users()}
                  handles={handles()}
                  channels={channels.channels()}
                  uploads={stores.media ? uploads : undefined}
                  media={stores.media}
                />
              </Show>
            </div>
            <Show when={infoMessageId() != null}>
              <MessageInfoPanel
                channel={channels.activeChannel()}
                message={infoMessage()}
                sender={usersByName().get(infoMessage()?.from ?? '')}
                currentUsername={activeUsername()}
                onClose={() => setInfoMessageId(null)}
              />
            </Show>
          </div>
          <Show when={shownDesign()}>
            {(design) => <LiveDesignPane design={design()} designs={stores.liveDesigns} refreshLink={stores.attachmentLinks?.refresh} />}
          </Show>
        </div>
        <Show when={subChannelParent()}>
          {(parent) => (
            <CreateChannelDialog
              open={subChannelOpen()}
              parentChannel={parent()}
              onCreate={handleCreateSubChannel}
              onClose={() => setSubChannelOpen(false)}
            />
          )}
        </Show>
        <InviteDialog
          channel={channels.activeChannel()}
          users={users.users()}
          open={inviteOpen()}
          onInvite={handleInvite}
          onClose={() => setInviteOpen(false)}
        />
        <RenameChannelDialog
          open={renameOpen()}
          channel={channels.activeChannel()}
          uuid={activeChannelObj()?.uuid}
          displayName={activeChannelObj()?.displayName}
          onDisplayName={activeChannelObj()?.parentName ? undefined : handleDisplayName}
          onRename={handleRename}
          aliases={activeChannelObj()?.aliases}
          onAddAlias={handleAddAlias}
          onRemoveAlias={(alias) => getClient().removeChannelAlias(alias)}
          onClose={() => setRenameOpen(false)}
        />
        <SetTeamDialog
          open={teamOpen()}
          channel={channels.activeChannel()}
          team={activeChannelObj()?.team}
          teams={teamChoices()}
          onSave={handleSetTeam}
          onClose={() => setTeamOpen(false)}
        />
        <MoveChannelDialog
          open={moveOpen()}
          channel={activeChannelObj()}
          channels={channels.channels()}
          canChangeTeam={permissions.can('set_channel_team')}
          onMove={handleMove}
          onClose={() => setMoveOpen(false)}
        />
        <ChannelVisibilityDialog
          open={visibilityOpen()}
          channel={channels.activeChannel()}
          isPublic={Boolean(activeChannelObj()?.public)}
          onConfirm={handleVisibility}
          onClose={() => setVisibilityOpen(false)}
        />
        <AgentHoldDialog control={stores.holds} />
        <ChannelDefaultDialog
          open={defaultOpen()}
          channel={channels.activeChannel()}
          isDefault={Boolean(activeChannelObj()?.default)}
          onConfirm={handleDefault}
          onClose={() => setDefaultOpen(false)}
        />
        <WakeAgentsDialog
          open={wakeAgentsOpen()}
          channel={activeChannelObj()?.uuid || channels.activeChannel()}
          users={users.users()}
          onClose={() => setWakeAgentsOpen(false)}
        />
        <void-dialog size="sm" open={archiveOpen() || undefined}
          ref={voidEvents('void-dialog', { 'void-close': () => setArchiveOpen(false) })}
        >
          <void-dialog-title>Archive #{channels.activeChannel()}</void-dialog-title>
          <void-dialog-body>
            <div class="sf-settings__desc">
              Archiving hides #{channels.activeChannel()} from the active channel list and prevents new messages while keeping full history readable in Settings &rarr; Archived.
            </div>
          </void-dialog-body>
          <void-dialog-actions>
            <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => setArchiveOpen(false) })}>
              Cancel
            </void-button>
            <void-button
              variant="filled"
              disabled={archiving() || undefined}
              ref={voidEvents('void-button', { 'void-click': () => void handleArchiveConfirm() })}
            >
              {archiving() ? 'Archiving…' : 'Archive'}
            </void-button>
          </void-dialog-actions>
        </void-dialog>
      </Show>
      </Show>
      }>
        <div class="sf-main__header sf-feed__header">
          <span class="sf-main__channel-name">Latest feed</span>
          <void-spacer />
          <void-select
            size="sm"
            class="sf-main__notify"
            aria-label="Feed filter"
            value={feed!.filter()}
            ref={voidEvents('void-select', {
              'void-change': (e) => {
                const next = e.detail.value;
                if (next === 'all' || next === 'mentions') feed!.setFilter(next as FeedFilter);
              },
            })}
          >
            <select value={feed!.filter()}>
              <option value="all">All messages</option>
              <option value="mentions">Mentions only</option>
            </select>
          </void-select>
        </div>
        <void-divider />
        <div class="sf-chat-body">
          <div class="sf-chat-col">
            <Show
              when={canHistory()}
              fallback={
                <div class="sf-messages sf-messages--center sf-muted">
                  You don't have permission to view message history.
                </div>
              }
            >
              <Show
                when={feedMessages().length > 0 || feed!.loading()}
                fallback={
                  <div class="sf-messages sf-messages--center">
                    <void-empty>
                      <h3>{feed!.filter() === 'mentions' ? 'No mentions yet' : 'No messages yet'}</h3>
                      <p>Messages from channels you have joined show up here.</p>
                    </void-empty>
                  </div>
                }
              >
                <MessageArea
                  feedMode
                  channel={`latest-feed:${feed!.filter()}`}
                  messages={feedMessages()}
                  knownUsers={knownUsers()}
                  usersByName={usersByName()}
                  handlesBySlug={handlesBySlug()}
                  agentControl={stores.holds}
                  knownChannels={knownChannels()}
                  channelLabels={channelLabels()}
                  channelAliases={channelAliases()}
                  onSelectChannel={(ch) => channels.setActiveChannel(ch)}
                  onNavigateDeepLink={navigateToDeepLink}
                  onShowInfo={(id) => setInfoMessageId((cur) => (cur === id ? null : id))}
                  infoMessageId={infoMessageId()}
                  onShowReferences={showReferences}
                  onRemovePreviews={(id) => void feed!.removeLinkPreviews(id)}
                  canReact={canSend()}
                  customMedia={stores.customMedia}
                  onToggleReaction={(messageId, emoji) => void feed!.toggleReaction(messageId, emoji)}
                  onAnswer={feed!.answerQuestion}
                  onToggleChecklist={feed!.toggleChecklist}
                  currentUserType={usersByName().get(activeUsername())?.type}
                  currentUsername={activeUsername()}
                  refreshLink={stores.attachmentLinks?.refresh}
                  shares={stores.attachmentShares}
                  liveDesigns={stores.liveDesigns}
                  hasMore={feed!.hasMore()}
                  loadingOlder={feed!.loadingOlder()}
                  onLoadOlder={feed!.loadOlder}
                />
              </Show>
            </Show>
          </div>
          <Show when={infoMessageId() != null}>
            <MessageInfoPanel
              channel={infoMessage()?.channel ?? ''}
              message={infoMessage()}
              sender={usersByName().get(infoMessage()?.from ?? '')}
              currentUsername={activeUsername()}
              onClose={() => setInfoMessageId(null)}
            />
          </Show>
        </div>
      </Show>
        <Show when={stores.attachmentShares}>{(shares) => <ShareLinkDialog shares={shares()} />}</Show>
        <ReferencesDialog
          target={referencesTarget()}
          channels={channels.channels()}
          dms={channels.dms()}
          knownUsers={knownUsers()}
          usersByName={usersByName()}
          handlesBySlug={handlesBySlug()}
          knownChannels={knownChannels()}
          channelAliases={channelAliases()}
          currentUsername={activeUsername()}
          currentUserType={usersByName().get(activeUsername())?.type}
          refreshLink={stores.attachmentLinks?.refresh}
          onNavigateDeepLink={navigateToDeepLink}
          onClose={() => setReferencesTarget(null)}
        />
        <QuickSwitcher
          open={switcherOpen()}
          channels={channels.channels()}
          dms={channels.dms()}
          unreads={unreadStore?.unreads?.() ?? []}
          users={users.users()}
          activeChannel={channels.activeChannel()}
          currentUsername={activeUsername()}
          onSelect={(ch) => channels.setActiveChannel(ch)}
          onClose={() => setSwitcherOpen(false)}
        />
        <SearchDialog
          open={channels.searchOpen?.() ?? false}
          client={getClient}
          channels={channels.channels()}
          dms={channels.dms()}
          currentUsername={activeUsername()}
          onView={(hit) => void viewSearchHit(hit)}
          onClose={() => channels.setSearchOpen?.(false)}
        />
    </>
  );
}
