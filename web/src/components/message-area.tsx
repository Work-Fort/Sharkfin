// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup, onSettled, untrack } from 'solid-js';
import type { AnswerInput, AnswerOutcome } from '../lib/question';
import type { CustomEmojiSpan, Handle, Message as Msg, ReactionSelector, ReadCursor, User } from '@workfort/sharkfin-client';
import { formatDateLabel, isSameDay } from '../lib/date';
import type { DeepLinkTarget } from '../lib/deeplink';
import { hasExplicitMentions } from '../lib/mentions';
import { isBotType } from '../lib/identity-type';
import { dropRoom, scrollIntoPlace, watchHoverTarget } from '../lib/hover-target';
import { imageSize } from '../lib/image-size';
import type { CustomMediaStore } from '../stores/custom-media';
import type { AttachmentShares } from '../stores/attachment-shares';
import type { LiveDesignStore } from '../stores/live-designs';
import type { RefreshLink } from './attachments';
import { parseCommandCard } from '../lib/commands';
import { MessageShapes } from './loading-shapes';
import { Message } from './message';
import { MessageDrawer } from './message-drawer';
import { PendingMessages } from './pending-messages';
import { watchLongPress } from '../lib/long-press';
import { createNarrowPane } from '../lib/pane-layout';
import { mouseInput, touchInput, watchTouchInput } from '../lib/touch-input';
import { domEvent, voidEvents } from '../lib/void-events';
import type { JSX } from '@solidjs/web';
import { holdTargetOf } from '../lib/holds';
import type { HoldStore } from '../stores/holds';
import type { OutboxItem } from '../stores/outbox';

/** Something shown among the messages that isn't one (a command card only you see), by time. */
export interface EphemeralRow {
  id: string;
  /** ms since the epoch. */
  at: number;
}

interface MessageAreaProps {
  channel?: string;
  /** The channel is a direct message, so its name means nothing to people. */
  isDM?: boolean;
  /** Mentions that can't read the channel, by ID of a message you just sent. */
  unreadableMentions?: ReadonlyMap<number, string[]>;
  messages: Msg[];
  knownUsers?: ReadonlySet<string>;
  /** Live user records, for the cards of senders and mentioned users. */
  usersByName?: ReadonlyMap<string, User>;
  handlesBySlug?: ReadonlyMap<string, Handle>;
  /** Holds and releases agents from their cards; missing hides the controls. */
  agentControl?: HoldStore;
  knownChannels?: ReadonlySet<string>;
  /** Display names by channel name, for the source tags in feed mode. */
  channelLabels?: ReadonlyMap<string, string>;
  channelAliases?: ReadonlyMap<string, string>;
  onSelectChannel?: (channel: string) => void;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  onInsertReference?: (ref: string) => void;
  onShowInfo?: (messageId: number) => void;
  infoMessageId?: number | null;
  /** Lists the later messages that link to a message. */
  onShowReferences?: (messageId: number) => void;
  /** Removes the link previews of the viewer's own message for everyone. */
  onRemovePreviews?: (messageId: number) => void;
  canReact?: boolean;
  onToggleReaction?: (messageId: number, emoji: ReactionSelector) => void;
  /** The custom emojis to react with. */
  customMedia?: CustomMediaStore;
  /** Answers a question card; missing makes cards read-only. */
  onAnswer?: (messageId: number, answer: AnswerInput) => Promise<AnswerOutcome>;
  /** Ticks or unticks a checklist item; missing makes checklists read-only. */
  onToggleChecklist?: (messageId: number, itemId: string, checked: boolean) => Promise<unknown>;
  currentUserType?: string;
  refreshLink?: RefreshLink;
  shares?: AttachmentShares;
  /** Shows live designs as cards; missing leaves the text of their messages. */
  liveDesigns?: LiveDesignStore;
  readCursors?: ReadCursor[];
  currentUsername?: string;
  highlightMessageId?: number | null;
  highlightSeq?: number;
  detachedFromTail?: boolean;
  hasMore?: boolean;
  loadingOlder?: boolean;
  onLoadOlder?: () => Promise<boolean> | void;
  loadingNewer?: boolean;
  /** Loads the page after a detached list; missing leaves only the jump to the latest message. */
  onLoadNewer?: () => Promise<boolean> | void;
  unreadCountOnEntry?: number;
  onJumpToLatest?: () => void;
  scrollToBottomTrigger?: number;
  /** The first messages are on their way: shapes fill the empty list. */
  loading?: boolean;
  /**
   * Latest feed: messages come from many channels (each carries `channel`).
   * Shows a channel tag per message and never groups across channels.
   */
  feedMode?: boolean;
  /** Rows only you see (command cards), placed among the messages by time. */
  ephemeral?: readonly EphemeralRow[];
  /** Renders an ephemeral row by ID (rows stay mounted while their content changes). */
  renderEphemeral?: (id: string) => JSX.Element;
  /** Your messages waiting to be sent here, shown after all others. */
  pending?: readonly OutboxItem[];
  onCancelPending?: (id: string) => void;
  onRetryPending?: (id: string) => void;
}

const CONTINUATION_WINDOW_MS = 5 * 60 * 1000;
const BOTTOM_THRESHOLD_PX = 40;
const JUMP_LATEST_THRESHOLD_PX = 120;
const TOP_LOAD_THRESHOLD_PX = 80;
const BOTTOM_LOAD_THRESHOLD_PX = 160;
const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::\d+)?\]\s+/i;

function isStructuredMessage(msg: Msg): boolean {
  return (
    isBotType(msg.fromType) ||
    msg.serviceCard !== undefined ||
    msg.from === 'alertmanager' ||
    ALERT_LINE_RE.test(msg.body) ||
    // Framed as a message from its app, with no name above it to go on from.
    parseCommandCard(msg.metadata) !== null
  );
}

/** The picked emojis of a message not sent yet, by name: their pictures come with the message itself. */
function pendingSpans(item: OutboxItem): CustomEmojiSpan[] | undefined {
  if (!item.customEmojiSpans) return undefined;
  const points = Array.from(item.body);
  return item.customEmojiSpans.map((s) => ({ ...s, fallbackName: points.slice(s.start + 1, s.end - 1).join('') }));
}

function formatSeenBy(readers: string[]): string {
  if (readers.length <= 3) return `Seen by ${readers.join(', ')}`;
  return `Seen by ${readers.slice(0, 3).join(', ')} +${readers.length - 3}`;
}

const READER_INPUTS = ['wheel', 'touchstart', 'touchmove', 'pointerdown', 'keydown'] as const;
// Keys that scroll the list. Any other key (typing, Alt+Tab back to the window) does not.
const SCROLL_KEYS = new Set(['PageUp', 'PageDown', 'Home', 'End', 'ArrowUp', 'ArrowDown', ' ', 'Spacebar']);
const EDITABLE_SELECTOR = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])';
// Question cards (A2UI surfaces): their buttons and fields are answered, not scrolled.
const CARD_SELECTOR = '.sf-question, void-a2ui-surface';

/** What a click in the list would act on: a message's action bar, or a card. Not what the bar opened. */
function clickTargetOf(el: Element): HTMLElement | null {
  const card = el.closest<HTMLElement>('.sf-question, .sf-agent-card');
  if (card) return card;
  return el.closest('void-popover-content') ? null : el.closest<HTMLElement>('.sf-msg__actions');
}

/** The event comes from a field or from inside a question card, through open shadow roots too. */
function fromFieldOrCard(ev: Event): boolean {
  const path = typeof ev.composedPath === 'function' ? ev.composedPath() : [];
  const nodes = path.length > 0 ? path : [ev.target];
  for (const node of nodes) {
    if (!(node instanceof Element)) continue;
    if (node.matches(EDITABLE_SELECTOR) || node.matches(CARD_SELECTOR)) return true;
    if ((node as HTMLElement).isContentEditable) return true;
  }
  return false;
}
// How long after the reader's own input a scroll is still taken as theirs (a fling or a smooth scroll goes on).
const READER_SCROLL_MS = 1000;

interface ScrollAnchor {
  /** The row, by message ID so that it is still found after its element is replaced. */
  id: number | null;
  /** The row itself, for a message without an ID. */
  el: HTMLElement;
  topFraction: number;
  relTop: number;
  /** For a row cut off by the top edge: the height of its link previews, how much is cut off, and the row after it, if in view. */
  previews?: { height: number; hidden: number; next: { id: number | null; el: HTMLElement; relTop: number } | null };
}

const previewsHeight = (row: HTMLElement) => row.querySelector('.sf-msg__previews')?.getBoundingClientRect().height ?? 0;

export function MessageArea(props: MessageAreaProps) {
  let messagesEl!: HTMLDivElement;
  let contentEl!: HTMLDivElement;
  let pinnedToBottom = true;
  // Pinned to the end of a detached list, until the latest page replaces it: being there is not the
  // reader scrolling on, so it loads no page.
  let awaitingTail = false;
  let lastTailKey: string | number | undefined;
  let latchedDividerForChannel = false;
  let lastScrollTop = 0;
  let lastScrollHeight = 0;
  let lastClientHeight = 0;
  let lastClientWidth = 0;
  let scrollAnchor: ScrollAnchor | null = null;
  let anchorAdjustTarget: number | null = null;
  let lastReaderInput = -Infinity;
  let lastWheelUp = -Infinity;
  let scrolledHighlightKey: string | null = null;
  let settleFrame: number | null = null;
  let pendingHighlight: { key: string; firstId: number | undefined } | null = null;
  // The jump whose target the reader moved away from while it was still highlighted.
  let releasedKey: string | null = null;
  // A jump whose target is loaded, but which waits for the pane to have a size.
  let unplacedJump: { key: string; targetId: number } | null = null;
  // While a message's emoji picker or menu is open, or the mouse is on its action bar or card, its row stays in place
  // and pinnedToBottom is false (#sharkfin#2496, #sharkfin#5107). `resume`: go back to following the tail after that.
  let hold: { row: HTMLElement; resume: boolean } | null = null;
  let openOverlays = 0;
  let pointerPressed = false;
  let hover: ReturnType<typeof watchHoverTarget> | undefined;

  /** Whether the list is detached, for code that also runs in effects. */
  const isDetached = () => untrack(() => Boolean(props.detachedFromTail));

  function cancelSettle() {
    if (settleFrame !== null) cancelAnimationFrame(settleFrame);
    settleFrame = null;
  }

  onCleanup(cancelSettle);

  const [showJumpLatest, setShowJumpLatest] = createSignal(false);
  // Held for the mouse alone, and back to the tail once it leaves: a button to go there would only come up over the
  // action bar that the mouse is on.
  const [resumesOnLeave, setResumesOnLeave] = createSignal(false);
  const [newBelowCount, setNewBelowCount] = createSignal(0);
  const [newDividerId, setNewDividerId] = createSignal<number | null>(null);

  function highlightKey(): string | null {
    const id = props.highlightMessageId;
    return id == null ? null : `${props.channel ?? ''}:${id}:${props.highlightSeq ?? 0}`;
  }

  /** A jump is loading its target or holding it in place, so nothing else may move the list. */
  function jumpActive(): boolean {
    const key = highlightKey();
    return key !== null && key !== releasedKey;
  }

  /** The target has been scrolled to, and stays where it is until the reader moves or the highlight ends. */
  function isHolding(): boolean {
    return jumpActive() && scrolledHighlightKey === highlightKey();
  }

  function endJump() {
    cancelSettle();
    releasedKey = highlightKey();
    unplacedJump = null;
  }

  function onOverlayOpenChange(open: boolean, row: HTMLElement) {
    if (!open) {
      openOverlays--;
      noteHold();
      releaseHold();
      return;
    }
    openOverlays++;
    if (jumpActive()) endJump();
    holdRow(row);
  }

  function onHover(target: HTMLElement | null) {
    if (!target) {
      releaseHold();
      return;
    }
    const row = target.closest<HTMLElement>('.sf-msg');
    // An open overlay and a jump hold their own message.
    if (!row || openOverlays > 0 || awaitingTail || jumpActive() || hold?.row === row) return;
    holdRow(row);
  }

  function holdRow(row: HTMLElement) {
    hold = { row, resume: hold?.resume ?? pinnedToBottom };
    pinnedToBottom = false;
    noteHold();
    captureScrollAnchor(messagesEl);
    recordScrollMetrics(messagesEl);
  }

  function noteHold() {
    setResumesOnLeave(hold !== null && hold.resume && openOverlays === 0);
  }

  /** Ends the hold without moving the list, but for the room that only the hold gave it. */
  function dropHold(): boolean {
    hold = null;
    noteHold();
    return Boolean(contentEl) && dropRoom(contentEl);
  }

  function releaseHold() {
    // A press outside closes the overlay before its click: moving the list now would pull the click's target away.
    if (!hold || openOverlays > 0 || pointerPressed) return;
    // Still on the action bar or card, unless the reader went on with the keyboard, such as by Escape.
    if (hover?.current() && untrack(mouseInput)) return;
    const { resume } = hold;
    const moved = dropHold();
    if (!resume || isDetached()) {
      if (moved) {
        restoreScrollAnchor(messagesEl);
        recordScrollMetrics(messagesEl);
        captureScrollAnchor(messagesEl);
      }
      return;
    }
    pinnedToBottom = true;
    setShowJumpLatest(false);
    setNewBelowCount(0);
    // WebKit scrolls a turn of the wheel over many frames. The first of them is still near the end, and going back there
    // would stop the rest; the next one leaves the end.
    if (isNearBottom(messagesEl) && performance.now() - lastWheelUp < READER_SCROLL_MS) return;
    scheduleScrollBottom();
  }

  // Touch gives the text the action bar's room. Only once the press is over: text that wraps anew would move what is
  // being pressed.
  const [touchLayout, setTouchLayout] = createSignal(untrack(touchInput));
  const followTouch = () => {
    if (!pointerPressed) setTouchLayout(untrack(touchInput));
  };
  createEffect(touchInput, followTouch, { defer: true });

  function onPointerPress(ev: Event) {
    pointerPressed = ev.type === 'pointerdown';
    if (!pointerPressed) setTimeout(followTouch);
    // After the click, which may have opened another overlay.
    if (!pointerPressed && hold) setTimeout(releaseHold);
  }

  /** Input by which the reader moves the list, as opposed to typing in or clicking on its contents. */
  function isReaderScrollInput(ev: Event): boolean {
    if (ev.type === 'keydown') {
      return SCROLL_KEYS.has((ev as KeyboardEvent).key) && !fromFieldOrCard(ev);
    }
    if (ev.type === 'pointerdown') {
      // Only on the list itself, which is its scrollbar; a press on a row or a card is not a scroll.
      return ev.target === messagesEl && !fromFieldOrCard(ev);
    }
    return true;
  }

  function onReaderInput(ev: Event) {
    if (!isReaderScrollInput(ev)) return;
    lastReaderInput = performance.now();
    if (ev instanceof WheelEvent) lastWheelUp = ev.deltaY < 0 ? lastReaderInput : -Infinity;
    awaitingTail = false;
    if (isHolding()) endJump();
  }

  /** The message whose drawer is or was last open; it keeps its contents while it slides out. */
  const [drawerMessageId, setDrawerMessageId] = createSignal<number | null>(null);
  const [drawerOpen, setDrawerOpen] = createSignal(false);
  const drawerMessage = createMemo(() => {
    const id = drawerMessageId();
    return id === null ? undefined : props.messages.find((m) => m.id === id);
  });
  let drawerRow: HTMLElement | null = null;

  function openDrawer(row: HTMLElement) {
    const id = Number(row.dataset.messageId);
    if (!id || drawerRow) return;
    drawerRow = row;
    onOverlayOpenChange(true, row);
    setDrawerMessageId(id);
    setDrawerOpen(true);
  }

  function closeDrawer() {
    if (!drawerRow) return;
    const row = drawerRow;
    drawerRow = null;
    setDrawerOpen(false);
    onOverlayOpenChange(false, row);
  }

  createEffect(
    () => props.channel,
    () => closeDrawer(),
    { defer: true },
  );
  // The message went away, such as when a jump replaced the loaded ones.
  createEffect(
    () => drawerMessage() === undefined,
    (gone) => {
      if (gone) closeDrawer();
    },
  );

  onSettled(() => {
    const stopInput = watchTouchInput();
    const stopLongPress = watchLongPress(messagesEl, '.sf-msg[data-message-id]', openDrawer);
    return () => {
      stopLongPress();
      stopInput();
    };
  });

  function rowById(id: number): HTMLElement | null {
    return messagesEl?.querySelector<HTMLElement>(`.sf-msg[data-message-id="${id}"]`) ?? null;
  }

  function anchorAt(row: HTMLElement, relTop: number, height: number): ScrollAnchor {
    return {
      id: Number(row.dataset.messageId) || null,
      el: row,
      topFraction: relTop < 0 ? Math.min(1, -relTop / height) : 0,
      relTop: Math.max(0, relTop),
    };
  }

  function recordScrollMetrics(el: HTMLElement) {
    lastScrollTop = el.scrollTop;
    lastScrollHeight = el.scrollHeight;
    lastClientHeight = el.clientHeight;
    lastClientWidth = el.clientWidth;
  }

  function captureScrollAnchor(scroller: HTMLElement) {
    if (pinnedToBottom && !jumpActive()) {
      scrollAnchor = null;
      return;
    }
    const scrollerRect = scroller.getBoundingClientRect();
    if (scrollerRect.height <= 0) return;
    if (hold) {
      const rect = hold.row.getBoundingClientRect();
      if (rect.height > 0 && rect.bottom > scrollerRect.top + 1) {
        const relTop = rect.top - scrollerRect.top;
        scrollAnchor = { ...anchorAt(hold.row, relTop, rect.height), topFraction: 0, relTop };
        return;
      }
    }
    const rows = scroller.querySelectorAll<HTMLElement>('.sf-msg');
    for (const [i, row] of rows.entries()) {
      const rect = row.getBoundingClientRect();
      if (rect.height <= 0) continue;
      if (rect.bottom > scrollerRect.top + 1) {
        scrollAnchor = anchorAt(row, rect.top - scrollerRect.top, rect.height);
        if (scrollAnchor.topFraction > 0) {
          const next = rows[i + 1];
          const relTop = next ? next.getBoundingClientRect().top - scrollerRect.top : Infinity;
          scrollAnchor.previews = {
            height: previewsHeight(row),
            hidden: scrollerRect.top - rect.top,
            next: next && relTop < scrollerRect.height ? { id: Number(next.dataset.messageId) || null, el: next, relTop } : null,
          };
        }
        return;
      }
    }
    scrollAnchor = null;
  }

  function restoreScrollAnchor(scroller: HTMLElement) {
    if (!scrollAnchor) return;
    const row = scrollAnchor.id === null ? scrollAnchor.el : rowById(scrollAnchor.id);
    if (!row || !scroller.contains(row)) return;
    const scrollerRect = scroller.getBoundingClientRect();
    const rowRect = row.getBoundingClientRect();
    if (scrollerRect.height <= 0 || rowRect.height <= 0) return;
    let targetRelTop =
      scrollAnchor.topFraction > 0
        ? -(scrollAnchor.topFraction * rowRect.height)
        : scrollAnchor.relTop;
    let currentRelTop = rowRect.top - scrollerRect.top;
    const { previews } = scrollAnchor;
    if (previews && Math.abs(previewsHeight(row) - previews.height) >= 0.5) {
      // A card came or went at the end of the row: the part of the row that is out of view says nothing about what the
      // reader sees, which is the rows after it.
      const next = previews.next && (previews.next.id === null ? previews.next.el : rowById(previews.next.id));
      if (next && scroller.contains(next)) {
        targetRelTop = previews.next!.relTop;
        currentRelTop = next.getBoundingClientRect().top - scrollerRect.top;
      } else {
        targetRelTop = -previews.hidden;
      }
    }
    const delta = currentRelTop - targetRelTop;
    if (Math.abs(delta) < 0.5) return;
    if (hold) {
      const before = scroller.scrollTop;
      scrollIntoPlace(scroller, contentEl, () => row.getBoundingClientRect().top - scrollerRect.top - targetRelTop);
      if (scroller.scrollTop !== before) anchorAdjustTarget = scroller.scrollTop;
      recordScrollMetrics(scroller);
      return;
    }
    const maxScroll = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
    const nextTop = Math.min(maxScroll, Math.max(0, scroller.scrollTop + delta));
    anchorAdjustTarget = nextTop;
    scroller.scrollTop = nextTop;
    recordScrollMetrics(scroller);
  }

  /** The list or its content changed size since the metrics were last recorded. */
  function paneResized(el: HTMLElement): boolean {
    return el.scrollHeight !== lastScrollHeight || el.clientHeight !== lastClientHeight || el.clientWidth !== lastClientWidth;
  }

  function isNearBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD_PX;
  }

  function distanceFromBottom(el: HTMLElement): number {
    return Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
  }

  function pinScrollBottom() {
    if (!messagesEl || !pinnedToBottom || jumpActive()) return;
    scrollAnchor = null;
    anchorAdjustTarget = null;
    messagesEl.scrollTop = messagesEl.scrollHeight;
    recordScrollMetrics(messagesEl);
  }

  function scheduleScrollBottom() {
    if (!messagesEl || !pinnedToBottom || jumpActive()) return;
    pinScrollBottom();
    queueMicrotask(pinScrollBottom);
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => {
        pinScrollBottom();
        requestAnimationFrame(pinScrollBottom);
      });
    }
  }

  /** Goes to the end of the list, and follows it. */
  function goToEnd() {
    dropHold();
    endJump();
    jumpGeneration++;
    pinnedToBottom = true;
    awaitingTail = isDetached();
    // What the reader scrolled before this no longer counts: scrolls from here on are the list's own.
    lastReaderInput = -Infinity;
    setShowJumpLatest(false);
    setNewBelowCount(0);
    scheduleScrollBottom();
  }

  function jumpToLatest() {
    if (!messagesEl) return;
    goToEnd();
    props.onJumpToLatest?.();
  }

  let loadingOlderInFlight = false;
  let loadingNewerInFlight = false;
  // Bumped on channel switch: an older page requested before it is no longer ours.
  let channelGeneration = 0;
  // Bumped when a jump places the viewport, so an older page that was in flight
  // does not move the reader back to where it was requested.
  let jumpGeneration = 0;

  async function handleLoadOlder() {
    if (!props.onLoadOlder || !props.hasMore || props.loadingOlder || loadingOlderInFlight || loadingNewerInFlight || !messagesEl) return;
    loadingOlderInFlight = true;
    const prevHeight = messagesEl.scrollHeight;
    const prevTop = messagesEl.scrollTop;
    const channelGen = channelGeneration;
    const jumpGen = jumpGeneration;
    pinnedToBottom = false;
    captureScrollAnchor(messagesEl);
    let prepended = false;
    try {
      prepended = (await props.onLoadOlder()) !== false;
    } finally {
      // After a channel switch the flag and the viewport belong to the new channel.
      if (channelGen === channelGeneration) {
        loadingOlderInFlight = false;
        if (prepended) {
          keepPlaceAfterPrepend(prevTop, prevHeight, channelGen, jumpGen);
        } else if (messagesEl && !props.detachedFromTail && isNearBottom(messagesEl)) {
          if (hold) hold.resume = true;
          else pinnedToBottom = true;
          noteHold();
        }
      }
    }
  }

  function keepPlaceAfterPrepend(prevTop: number, prevHeight: number, channelGen: number, jumpGen: number) {
    const restore = () => {
      if (!messagesEl || channelGen !== channelGeneration) return;
      if (isHolding()) {
        positionDeepLinkTarget(props.highlightMessageId!);
      } else if (pinnedToBottom && !jumpActive()) {
        pinScrollBottom();
      } else if (pinnedToBottom || jumpGen !== jumpGeneration) {
        // Moved while loading: hold the current anchor rather than recapturing it.
        restoreScrollAnchor(messagesEl);
      } else if (scrollAnchor) {
        // By the row, as the list's height also changes when messages go at its end.
        restoreScrollAnchor(messagesEl);
        recordScrollMetrics(messagesEl);
      } else {
        const delta = messagesEl.scrollHeight - prevHeight;
        if (delta > 0) messagesEl.scrollTop = prevTop + delta;
        recordScrollMetrics(messagesEl);
        captureScrollAnchor(messagesEl);
      }
    };
    restore();
    queueMicrotask(restore);
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(restore);
  }

  async function handleLoadNewer() {
    if (!props.onLoadNewer || !props.detachedFromTail || props.loadingNewer || !messagesEl) return;
    if (loadingNewerInFlight || loadingOlderInFlight) return;
    loadingNewerInFlight = true;
    const channelGen = channelGeneration;
    pinnedToBottom = false;
    awaitingTail = false;
    captureScrollAnchor(messagesEl);
    try {
      await props.onLoadNewer();
    } finally {
      if (channelGen === channelGeneration) {
        loadingNewerInFlight = false;
        keepPlaceAfterAppend(channelGen);
      }
    }
  }

  function loadNewerNearBottom() {
    if (props.detachedFromTail && distanceFromBottom(messagesEl) <= BOTTOM_LOAD_THRESHOLD_PX) void handleLoadNewer();
  }

  /** Messages may have gone at the top: keeps the reader's row in place, or follows the tail when they are at it. */
  function keepPlaceAfterAppend(channelGen: number) {
    const restore = () => {
      if (!messagesEl || channelGen !== channelGeneration) return;
      if (isHolding()) {
        positionDeepLinkTarget(props.highlightMessageId!);
        return;
      }
      if (jumpActive()) return;
      if (pinnedToBottom) {
        pinScrollBottom();
        return;
      }
      restoreScrollAnchor(messagesEl);
      recordScrollMetrics(messagesEl);
      if (hold) return;
      if (!props.detachedFromTail && isNearBottom(messagesEl)) {
        pinnedToBottom = true;
        setShowJumpLatest(false);
        setNewBelowCount(0);
        pinScrollBottom();
      } else {
        setShowJumpLatest(distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0);
      }
    };
    restore();
    queueMicrotask(restore);
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(restore);
  }

  onSettled(() => {
    const el = messagesEl;
    for (const type of READER_INPUTS) el.addEventListener(type, onReaderInput, { passive: true });
    const presses = ['pointerdown', 'pointerup', 'pointercancel'];
    for (const type of presses) window.addEventListener(type, onPointerPress, true);
    return () => {
      for (const type of READER_INPUTS) el.removeEventListener(type, onReaderInput);
      for (const type of presses) window.removeEventListener(type, onPointerPress, true);
    };
  });

  onSettled(() => {
    const watch = watchHoverTarget(messagesEl, { targetOf: clickTargetOf, onHover });
    hover = watch;
    return () => {
      hover = undefined;
      watch.stop();
    };
  });

  const pane = createNarrowPane();
  // Before the observer below, so that it sees the list as the new layout leaves it.
  onSettled(() => pane.watch(messagesEl));

  onSettled(() => {
    if (!messagesEl || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (unplacedJump) {
        placeJump(unplacedJump.key, unplacedJump.targetId);
      } else if (isHolding()) {
        positionDeepLinkTarget(props.highlightMessageId!);
      } else if (pinnedToBottom && !jumpActive()) {
        pinScrollBottom();
      } else if (!loadingOlderInFlight) {
        restoreScrollAnchor(messagesEl);
        // Even when nothing moved: a scroll after this is the reader's, not a correction to this size.
        recordScrollMetrics(messagesEl);
      }
      hover?.check();
    });
    ro.observe(messagesEl);
    if (contentEl) ro.observe(contentEl);
    return () => ro.disconnect();
  });

  const readersByMessageId = createMemo(() => {
    const map = new Map<number, string[]>();
    const cursors = props.readCursors;
    if (!cursors || cursors.length === 0 || props.messages.length === 0) return map;

    for (const rc of cursors) {
      if (rc.lastReadMessageId <= 0) continue;
      if (props.currentUsername && rc.username === props.currentUsername) continue;
      let targetMsgId: number | undefined;
      for (const m of props.messages) {
        if (m.id != null && m.id <= rc.lastReadMessageId && m.from !== rc.username) {
          targetMsgId = m.id;
        }
      }
      if (targetMsgId != null) {
        const list = map.get(targetMsgId);
        if (list) {
          list.push(rc.username);
        } else {
          map.set(targetMsgId, [rc.username]);
        }
      }
    }
    return map;
  });

  // Rows are keyed by message ID, not by object: a reaction or a fresh attachment link gives a
  // new object, and a new row would stop playback and close an open lightbox.
  const messagesByKey = createMemo(() => new Map<number | Msg, Msg>(props.messages.map((m) => [m.id ?? m, m])));
  const rows = createMemo(() => [...messagesByKey().keys()]);

  // Messages the keyboard can get to with its next step, from another message or from outside the list: a message mounts
  // its action bar when it is reached, which is too late for Shift+Tab to stop at.
  const [focusedId, setFocusedId] = createSignal<number | null>(null);
  const onFocusIn = domEvent('focusin', (e) => {
    const id = Number((e.target as Element).closest<HTMLElement>('.sf-msg[data-message-id]')?.dataset.messageId);
    if (id) setFocusedId(id);
  });
  const primed = createMemo(() => {
    const keys = rows();
    const at = keys.indexOf(focusedId() ?? -1);
    return new Set([keys[0], keys[keys.length - 1], ...(at < 0 ? [] : [keys[at - 1], keys[at], keys[at + 1]])]);
  });

  /** Ephemeral rows by the message they follow (null: before every message). */
  const ephemeralAfter = createMemo(() => {
    const map = new Map<number | Msg | null, EphemeralRow[]>();
    const list = props.ephemeral ?? [];
    if (!list.length) return map;
    const msgs = props.messages;
    for (const e of [...list].sort((a, b) => a.at - b.at)) {
      let key: number | Msg | null = null;
      for (let i = msgs.length - 1; i >= 0; i--) {
        const t = new Date(msgs[i].sentAt).getTime();
        if (!Number.isFinite(t) || t <= e.at) {
          key = msgs[i].id ?? msgs[i];
          break;
        }
      }
      const bucket = map.get(key);
      if (bucket) bucket.push(e);
      else map.set(key, [e]);
    }
    return map;
  });
  const renderEphemeralRows = (key: number | Msg | null) => (
    <For each={(ephemeralAfter().get(key) ?? []).map((e) => e.id)}>{(id) => props.renderEphemeral?.(id)}</For>
  );

  // Centre the target (or top-align one taller than the viewport) by setting
  // scrollTop directly, and anchor on it so later layout shifts keep it in place.
  // Returns false, having moved nothing, if the target or the pane has no size.
  function positionDeepLinkTarget(targetId: number): boolean {
    const targetEl = rowById(targetId);
    if (!targetEl) return false;
    const scrollerRect = messagesEl.getBoundingClientRect();
    const targetRect = targetEl.getBoundingClientRect();
    if (scrollerRect.height <= 0 || targetRect.height <= 0) return false;
    jumpGeneration++;
    const inset = Math.max(16, (scrollerRect.height - targetRect.height) / 2);
    const delta = targetRect.top - scrollerRect.top - inset;
    const maxScroll = Math.max(0, messagesEl.scrollHeight - messagesEl.clientHeight);
    const nextTop = Math.min(maxScroll, Math.max(0, messagesEl.scrollTop + delta));
    if (Math.abs(nextTop - messagesEl.scrollTop) >= 0.5) {
      anchorAdjustTarget = nextTop;
      messagesEl.scrollTop = nextTop;
    }
    recordScrollMetrics(messagesEl);
    scrollAnchor = anchorAt(targetEl, targetEl.getBoundingClientRect().top - scrollerRect.top, targetRect.height);
    // A target at the live tail keeps following new messages once the highlight ends.
    pinnedToBottom = !props.detachedFromTail && isNearBottom(messagesEl);
    if (pinnedToBottom) setNewBelowCount(0);
    setShowJumpLatest(
      !pinnedToBottom && (distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0),
    );
    return true;
  }

  // Makes the jump, or leaves it to the ResizeObserver while the pane has no size.
  function placeJump(key: string, targetId: number) {
    const targetEl = rowById(targetId);
    if (!targetEl) return;
    dropHold();
    cancelSettle();
    if (!positionDeepLinkTarget(targetId)) {
      unplacedJump = { key, targetId };
      pinnedToBottom = false;
      jumpGeneration++;
      targetEl.scrollIntoView?.({ block: 'center', behavior: 'auto' });
      return;
    }
    unplacedJump = null;
    scrolledHighlightKey = key;
    settleDeepLink(targetId, 2);
  }

  // Re-position for a couple of frames while custom elements and receipts settle.
  function settleDeepLink(targetId: number, frames: number) {
    if (frames <= 0 || typeof requestAnimationFrame !== 'function') return;
    settleFrame = requestAnimationFrame(() => {
      settleFrame = null;
      if (props.highlightMessageId !== targetId || !positionDeepLinkTarget(targetId)) return;
      settleDeepLink(targetId, frames - 1);
    });
  }

  // Reset scroll/unread state when switching channels. A memo, so only a different channel resets.
  // These effects are created in the order they must apply in (channel reset before the tail and
  // jump effects of the same update), and their apply phase runs after the rows are rendered.
  const channel = createMemo(() => props.channel);
  createEffect(
    () => channel(),
    () => {
      cancelSettle();
      channelGeneration++;
      loadingOlderInFlight = false;
      loadingNewerInFlight = false;
      awaitingTail = false;
      scrolledHighlightKey = null;
      pendingHighlight = null;
      releasedKey = null;
      unplacedJump = null;
      dropHold();
      pinnedToBottom = true;
      lastTailKey = undefined;
      lastScrollTop = 0;
      lastScrollHeight = 0;
      lastClientHeight = 0;
      lastClientWidth = 0;
      scrollAnchor = null;
      anchorAdjustTarget = null;
      latchedDividerForChannel = false;
      setShowJumpLatest(false);
      setNewBelowCount(0);
      setNewDividerId(null);
      scheduleScrollBottom();
    },
  );

  // Force-pin to bottom when the current user sends a message.
  createEffect(
    () => props.scrollToBottomTrigger,
    (seq) => {
      if (seq == null || seq <= 0) return;
      goToEnd();
    },
    { defer: true },
  );

  // Latch the unread "New" divider target message once per channel visit.
  createEffect(
    () => [props.unreadCountOnEntry ?? 0, props.messages] as const,
    ([count, list]) => {
      if (count <= 0) {
        if (latchedDividerForChannel) setNewDividerId(null);
        return;
      }
      if (latchedDividerForChannel || list.length === 0) return;
      const idx = Math.max(0, list.length - count);
      const target = list[idx];
      latchedDividerForChannel = true;
      setNewDividerId(target?.id ?? null);
    },
  );

  // Auto-scroll when messages or read receipts update at the tail, while pinned to bottom,
  // force-pin on self-sent tail messages, or count new incoming messages when scrolled up.
  createEffect(
    () => {
      const tail = props.messages[props.messages.length - 1];
      return [props.channel, tail?.id, tail?.sentAt, tail?.from, props.readCursors] as const;
    },
    ([, tailId, tailSent, tailFrom]) => {
      const tailKey = tailId ?? tailSent;
      // Paging also changes the last message: to a later one the reader scrolled to, or to an earlier one.
      const paged =
        isDetached() ||
        loadingNewerInFlight ||
        (typeof tailKey === 'number' && typeof lastTailKey === 'number' && tailKey < lastTailKey);
      const isNewTail = !paged && lastTailKey !== undefined && tailKey !== undefined && tailKey !== lastTailKey;
      const isOwnTail = Boolean(isNewTail && props.currentUsername && tailFrom === props.currentUsername);
      if (isOwnTail && hold) {
        hold.resume = true;
        noteHold();
      }
      if (isOwnTail && !hold) {
        pinnedToBottom = true;
        setShowJumpLatest(false);
        setNewBelowCount(0);
      } else if (isNewTail && !pinnedToBottom) {
        // Messages that arrive close together can reach this effect as one update.
        const since = lastTailKey;
        const arrived =
          typeof tailId === 'number' && typeof since === 'number'
            ? props.messages.filter((m) => (m.id ?? 0) > since).length
            : 1;
        setNewBelowCount((c) => c + arrived);
        setShowJumpLatest(true);
      }
      lastTailKey = tailKey;
      scheduleScrollBottom();
    },
  );

  // Position the target message when deep-linked, once per (channel, target, seq)
  // so later tail messages don't yank the reader back. Tracks props.messages (not
  // .length) so a replacement window of the same size still positions.
  // Never smooth-scroll here: it starts near scrollTop=0, which triggers loadOlder
  // and leaves the highlighted target off-screen (#sharkfin#3705).
  createEffect(
    () => [props.channel, props.highlightMessageId, props.highlightSeq, props.messages] as const,
    ([channel, targetId, seq]) => {
      if (targetId == null) {
        cancelSettle();
        const positioned = scrolledHighlightKey !== null;
        const missed =
          pendingHighlight !== null && pendingHighlight.key !== scrolledHighlightKey && unplacedJump === null;
        const replaced = missed && props.messages[0]?.id !== pendingHighlight!.firstId;
        scrolledHighlightKey = null;
        pendingHighlight = null;
        // The target was never found (deleted or bad id). If its lookup replaced
        // the window, the old scroll position means nothing: show the tail.
        if (replaced) {
          jumpGeneration++;
          pinnedToBottom = true;
          setShowJumpLatest(false);
          setNewBelowCount(0);
        }
        if (positioned || missed) scheduleScrollBottom();
        return;
      }
      const key = `${channel ?? ''}:${targetId}:${seq ?? 0}`;
      if (scrolledHighlightKey === key || releasedKey === key) return;
      unplacedJump = null;
      if (pendingHighlight?.key !== key) {
        pendingHighlight = { key, firstId: props.messages[0]?.id };
      }
      queueMicrotask(() => {
        if (!jumpActive() || highlightKey() !== key || scrolledHighlightKey === key) return;
        placeJump(key, targetId);
      });
    },
  );

  return (
    <div class="sf-messages-wrap">
      <Show when={props.loading && !props.messages.length && !props.ephemeral?.length && !props.pending?.length}>
        <div class="sf-messages__shapes"><MessageShapes /></div>
      </Show>
      <div
        class="sf-messages"
        data-image-size={imageSize()}
        data-touch={touchInput() ? '' : undefined}
        data-mouse={mouseInput() ? '' : undefined}
        data-narrow-pane={pane.narrow() ? '' : undefined}
        data-compact-actions={pane.narrow() || touchLayout() ? '' : undefined}
        ref={messagesEl}
        onScroll={() => {
          if (!messagesEl) return;
          if (anchorAdjustTarget !== null && Math.abs(messagesEl.scrollTop - anchorAdjustTarget) <= 1.5) {
            anchorAdjustTarget = null;
            recordScrollMetrics(messagesEl);
            return;
          }
          anchorAdjustTarget = null;
          if (hold) {
            if (paneResized(messagesEl) && performance.now() - lastReaderInput > READER_SCROLL_MS) {
              restoreScrollAnchor(messagesEl);
              recordScrollMetrics(messagesEl);
              return;
            }
            // The reader scrolled with the overlay open or the mouse on a target: hold the new place.
            const scrolled = Math.abs(messagesEl.scrollTop - lastScrollTop) > 1.5;
            if (scrolled) {
              hold.resume = !props.detachedFromTail && isNearBottom(messagesEl);
              noteHold();
              if (hold.resume) setNewBelowCount(0);
              setShowJumpLatest(
                !hold.resume && (distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0),
              );
            }
            recordScrollMetrics(messagesEl);
            captureScrollAnchor(messagesEl);
            // Something else may be under the mouse now.
            if (scrolled) hover?.recheck();
            if (messagesEl.scrollTop <= TOP_LOAD_THRESHOLD_PX && props.hasMore && !props.loadingOlder) {
              void handleLoadOlder();
            } else {
              loadNewerNearBottom();
            }
            return;
          }
          if (props.detachedFromTail && awaitingTail && pinnedToBottom && isNearBottom(messagesEl)) {
            recordScrollMetrics(messagesEl);
            return;
          }
          if (isHolding()) {
            if (Math.abs(messagesEl.scrollTop - lastScrollTop) <= 1.5) return;
            if (paneResized(messagesEl)) {
              // The browser's own correction to a new size, which the reader has no part in.
              positionDeepLinkTarget(props.highlightMessageId!);
              return;
            }
            // Nothing changed size, so the reader scrolled, if only by a way that sends no input
            // event to the list, such as the browser's own search or a screen reader.
            endJump();
          }
          if (
            !pinnedToBottom &&
            scrollAnchor &&
            !loadingOlderInFlight &&
            paneResized(messagesEl) &&
            performance.now() - lastReaderInput > READER_SCROLL_MS
          ) {
            // The same for the reader's own place. WebKit moves the list when it changes size (a wider
            // pane, smaller images), before the ResizeObserver runs; taking the row now at the top as the
            // new anchor would keep the place it moved to (#sharkfin#1193).
            restoreScrollAnchor(messagesEl);
            recordScrollMetrics(messagesEl);
            return;
          }
          if (!pinnedToBottom && !loadingOlderInFlight && lastScrollHeight > 0 && messagesEl.scrollHeight < lastScrollHeight) {
            // The list got shorter and the browser clamped scrollTop, perhaps down to the bottom. That is
            // not the reader going back to the tail, whatever they did just before: never re-pin here.
            // Keep the anchor so the ResizeObserver puts the list back once it grows again (#sharkfin#1557).
            if (scrollAnchor) restoreScrollAnchor(messagesEl);
            recordScrollMetrics(messagesEl);
            return;
          }
          cancelSettle();
          // The end of a detached list is not the tail: there is more to load.
          const nearBottom = !props.detachedFromTail && isNearBottom(messagesEl);
          if (nearBottom) {
            pinnedToBottom = true;
            scrollAnchor = null;
            setShowJumpLatest(false);
            setNewBelowCount(0);
            recordScrollMetrics(messagesEl);
          } else {
            const widthResized =
              pinnedToBottom &&
              lastClientWidth > 0 &&
              messagesEl.clientWidth !== lastClientWidth;
            const layoutGrew =
              pinnedToBottom &&
              lastScrollHeight > 0 &&
              (messagesEl.scrollHeight > lastScrollHeight || messagesEl.clientHeight < lastClientHeight) &&
              messagesEl.scrollTop >= lastScrollTop - 1;
            // The list was replaced, which can leave it near the top for a moment.
            const replaced =
              pinnedToBottom &&
              lastScrollHeight > 0 &&
              messagesEl.scrollHeight !== lastScrollHeight &&
              performance.now() - lastReaderInput > READER_SCROLL_MS;
            if ((widthResized || layoutGrew || replaced) && !props.detachedFromTail && !jumpActive()) {
              pinScrollBottom();
            } else {
              pinnedToBottom = false;
              setShowJumpLatest(distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0);
              recordScrollMetrics(messagesEl);
              captureScrollAnchor(messagesEl);
            }
          }
          if (pinnedToBottom) return;
          if (messagesEl.scrollTop <= TOP_LOAD_THRESHOLD_PX && props.hasMore && !props.loadingOlder) {
            void handleLoadOlder();
          } else {
            loadNewerNearBottom();
          }
        }}
      >
        <div
          class="sf-messages__content"
          ref={(el) => {
            contentEl = el;
            onFocusIn(el);
          }}
        >
          <Show when={props.onLoadOlder && (props.loadingOlder || props.hasMore || (props.hasMore === false && props.messages.length > 0))}>
            <div class="sf-messages__top">
              <Show
                when={props.loadingOlder}
                fallback={
                  <Show
                    when={props.hasMore}
                    fallback={<span class="sf-muted">Beginning of conversation</span>}
                  >
                    <void-button
                      size="sm"
                      variant="ghost"
                      ref={voidEvents('void-button', { 'void-click': () => void handleLoadOlder() })}
                    >
                      Load older messages
                    </void-button>
                  </Show>
                }
              >
                <void-spinner size="sm" />
                <span class="sf-muted">Loading older messages…</span>
              </Show>
            </div>
          </Show>
          {renderEphemeralRows(null)}
          <For each={rows()}>
            {(key, i) => {
              // Keeps the last message while its key leaves the list (the row is about to go).
              const row = createMemo<Msg>((last) => messagesByKey().get(key) ?? last!);
              const prev = () => (i() > 0 ? messagesByKey().get(rows()[i() - 1]!) : undefined);
              const isContinuation = () => {
                const msg = row();
                const p = prev();
                if (!p || p.from !== msg.from || p.sentAt == null) return false;
                if (props.feedMode && p.channel !== msg.channel) return false;
                if (!isSameDay(p.sentAt, msg.sentAt)) return false;
                // Workers share a name: each needs a card of its own, or a hold would hit the wrong one.
                if (holdTargetOf(p.metadata?.sender_metadata) !== holdTargetOf(msg.metadata?.sender_metadata)) return false;
                // One-line cards of a service stack below one sender line. Nothing else of a service goes on.
                const slim = p.serviceCard?.layout === 'slim' && msg.serviceCard?.layout === 'slim';
                if (!slim && (isStructuredMessage(p) || isStructuredMessage(msg))) return false;
                const gap = new Date(msg.sentAt).getTime() - new Date(p.sentAt).getTime();
                return gap >= 0 && gap <= CONTINUATION_WINDOW_MS;
              };
              const showDivider = () => i() > 0 && prev()?.sentAt != null && !isSameDay(prev()!.sentAt, row().sentAt);
              const showNewDivider = () => row().id != null && newDividerId() === row().id;
              const seenBy = () => (row().id != null ? readersByMessageId().get(row().id!) : undefined);

              return (
                <>
                  {showDivider() && (
                    <void-divider label={formatDateLabel(row().sentAt)} />
                  )}
                  <Show when={showNewDivider()}>
                    <void-divider class="sf-unread-divider" label="New" />
                  </Show>
                  <Message
                    channel={props.feedMode ? row().channel : props.channel}
                    showChannelTag={props.feedMode}
                    channelLabel={props.feedMode ? props.channelLabels?.get(row().channel ?? '') : undefined}
                    messageId={row().id}
                    messageSeq={row().seq || undefined}
                    primed={primed().has(key)}
                    highlighted={props.highlightMessageId != null && row().id === props.highlightMessageId}
                    from={row().from}
                    fromType={row().fromType}
                    sender={props.usersByName?.get(row().from)}
                    senderMetadata={row().metadata?.sender_metadata}
                    agentControl={props.agentControl}
                    body={row().body}
                    customEmojiSpans={row().customEmojiSpans}
                    customEmojis={row().customEmojis}
                    sticker={row().sticker}
                    attachments={row().attachments}
                    refreshLink={props.refreshLink}
                    shares={props.shares}
                    liveDesigns={props.liveDesigns}
                    sentAt={row().sentAt}
                    continuation={isContinuation()}
                    mentions={row().mentions}
                    unreadableMentions={row().id != null ? props.unreadableMentions?.get(row().id!) : undefined}
                    isDM={props.isDM}
                    mentionsExplicit={hasExplicitMentions(row())}
                    reactions={row().reactions}
                    canReact={props.canReact}
                    onToggleReaction={props.onToggleReaction}
                    customMedia={props.customMedia}
                    metadata={row().metadata}
                    serviceCard={row().serviceCard}
                    linkPreviews={row().linkPreviews}
                    linkPreviewsPending={row().linkPreviewsPending}
                    linkPreviewsRemoved={row().linkPreviewsRemoved}
                    onRemovePreviews={props.onRemovePreviews}
                    promptResponses={row().promptResponses}
                    checklistState={row().checklistState}
                    onAnswer={props.onAnswer}
                    onToggleChecklist={props.onToggleChecklist}
                    currentUserType={props.currentUserType}
                    currentUsername={props.currentUsername}
                    knownUsers={props.knownUsers}
                    usersByName={props.usersByName}
                    handlesBySlug={props.handlesBySlug}
                    knownChannels={props.knownChannels}
                    channelAliases={props.channelAliases}
                    onSelectChannel={props.onSelectChannel}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                    onInsertReference={props.onInsertReference}
                    onShowInfo={props.onShowInfo}
                    onShowReferences={props.onShowReferences}
                    onOverlayOpenChange={onOverlayOpenChange}
                    infoActive={props.infoMessageId != null && row().id === props.infoMessageId}
                  />
                  <Show when={seenBy() && seenBy()!.length > 0}>
                    <div class="sf-read-receipts" title={`Seen by ${seenBy()!.join(', ')}`}>
                      {formatSeenBy(seenBy()!)}
                    </div>
                  </Show>
                  {renderEphemeralRows(key)}
                </>
              );
            }}
          </For>
          <Show when={props.onLoadNewer && (props.detachedFromTail || props.loadingNewer)}>
            <div class="sf-messages__bottom">
              <Show
                when={props.loadingNewer}
                fallback={
                  <void-button
                    size="sm"
                    variant="ghost"
                    ref={voidEvents('void-button', { 'void-click': () => void handleLoadNewer() })}
                  >
                    Load newer messages
                  </void-button>
                }
              >
                <void-spinner size="sm" />
                <span class="sf-muted">Loading newer messages…</span>
              </Show>
            </div>
          </Show>
          <PendingMessages
            items={props.pending ?? []}
            onCancel={(id) => props.onCancelPending?.(id)}
            onRetry={(id) => props.onRetryPending?.(id)}
            renderMessage={(item) => (
              <Message
                primed
                channel={props.channel}
                from={props.currentUsername ?? ''}
                fromType={props.currentUserType}
                sender={props.usersByName?.get(props.currentUsername ?? '')}
                body={item.body}
                customEmojiSpans={pendingSpans(item)}
                sentAt={item.createdAt}
                isDM={props.isDM}
                knownUsers={props.knownUsers}
                usersByName={props.usersByName}
                handlesBySlug={props.handlesBySlug}
                knownChannels={props.knownChannels}
                channelAliases={props.channelAliases}
                onSelectChannel={props.onSelectChannel}
                onNavigateDeepLink={props.onNavigateDeepLink}
              />
            )}
          />
        </div>
      </div>
      <Show when={(showJumpLatest() && !resumesOnLeave()) || props.detachedFromTail}>
        <div class="sf-jump-latest">
          <void-button
            size="sm"
            variant="filled"
            color={newBelowCount() > 0 ? 'info' : 'default'}
            ref={voidEvents('void-button', { 'void-click': jumpToLatest })}
          >
            {newBelowCount() > 0 ? `${newBelowCount()} new ↓` : 'Jump to latest ↓'}
          </void-button>
        </div>
      </Show>
      <MessageDrawer
        open={drawerOpen()}
        message={drawerMessage()}
        sender={props.usersByName?.get(drawerMessage()?.from ?? '')}
        channel={props.feedMode ? drawerMessage()?.channel : props.channel}
        currentUsername={props.currentUsername}
        canReact={props.canReact}
        onToggleReaction={props.onToggleReaction}
        customMedia={props.customMedia}
        onInsertReference={props.onInsertReference}
        onShowReferences={props.onShowReferences}
        onRemovePreviews={props.onRemovePreviews}
        onViewInChannel={props.feedMode ? props.onNavigateDeepLink : undefined}
        onClose={closeDrawer}
      />
    </div>
  );
}
