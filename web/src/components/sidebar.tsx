// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, createMemo, For, onSettled, Show, untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Channel, ChannelTeam, DM, UnreadCount, User } from '@workfort/sharkfin-client';
import {
  buildChannelTree,
  channelLabel,
  channelLabelWithName,
  channelShortName,
  loadCollapsedParents,
  saveCollapsedParents,
  type ChannelTreeNode,
} from '../lib/channel-tree';
import { initialsFor } from '../lib/date';
import { titleWhenCutOff } from '../lib/cut-off-title';
import { navUrl, type NavEntry } from '../lib/nav-history';
import { dmPeerName, userPresenceStatus } from '../lib/dm';
import { SoundToggleButton } from './sound-toggle';
import { StarButton } from './star-button';
import { RowMenu } from './row-menu';
import { symbolOnly } from '../lib/button-state';
import { stopNativeClick } from '../lib/stop-click';
import { guardTaps } from '../lib/tap-guard';
import { createTouchScreen } from '../lib/touch-screen';
import { watchLongPress } from '../lib/long-press';
import { watchRowDrag } from '../lib/row-drag';
import {
  isUnreadDm,
  rankChannelTree,
  rankChildren,
  rankDms,
  rankMentionedChannels,
  rankStarredChannels,
  remainingChannels,
  unreadLookup,
} from '../lib/channel-rank';
import { needsTeamSections, ownTeamIds, reuseNodes, sameItems, sumUnreads, teamKeyOf } from '../lib/team-sections';
import { showSectionOf } from '../stores/team-sections';
import type { SidebarOrderStore } from '../stores/sidebar-order';
import { voidEvents } from '../lib/void-events';
import { Chevron, TeamSections, UnreadBadge } from './team-sections';

interface SidebarProps {
  channels: Channel[];
  /** The teams the person is in, listed before other teams. */
  myTeams?: ChannelTeam[];
  dms: DM[];
  unreads: UnreadCount[];
  users: User[];
  activeChannel: string;
  onSelectChannel: (channel: string) => void;
  currentUsername: string;
  onNewDM?: () => void;
  onNewChannel?: () => void;
  onNewSubChannel?: (parent: Channel) => void;
  onNewTeamChannel?: (team: ChannelTeam) => void;
  onToggleStar?: (channel: string, starred: boolean) => void;
  /** The reader's own order of sub-channels, and how to change it; A–Z without it. */
  order?: SidebarOrderStore;
  onOpenSettings?: () => void;
  soundEnabled?: boolean;
  onToggleSound?: () => void;
  /** Mark every joined channel and DM read (the Shift+Escape action). */
  onMarkAllRead?: () => void;
  can?: (permission: string) => boolean;
  hideTitle?: boolean;
  /** True while the Latest feed view is shown (no conversation row is active). */
  latestFeedActive?: boolean;
  onOpenLatestFeed?: () => void;
  /** True while the Stats page is shown (no conversation row is active). */
  statsActive?: boolean;
  onOpenStats?: () => void;
  /** True while the Storage page is shown (no conversation row is active). */
  storageActive?: boolean;
  onOpenStorage?: () => void;
  /** True while Decisions is shown (no conversation row is active). */
  decisionsActive?: boolean;
  /** Open cards that name the reader. */
  decisionsCount?: number;
  onOpenDecisions?: () => void;
  /** Opens the message search. */
  onOpenSearch?: () => void;
}

/** What a touch that was scrolling the list must not press. */
const TAP_CONTROLS = 'void-list-item, .sf-sidebar__feed-item, .sf-team__head, void-button';
/** The rows of sub-channels that can be sorted: those with a sibling. */
const SORTABLE = '.sf-channel-item--child[data-sort-in]';

/** A tab's count, short enough to fit beside its label in half of the sidebar. */
const tabCount = (n: number) => (n > 99 ? '99+' : String(n));
/** Without its "@" from 100 on, where only the red tells it from an unread count: in a wide font both don't fit. */
const mentionCount = (n: number) => (n > 99 ? tabCount(n) : `@${n}`);

/** Space presses a page link too, as it does the rows below. */
function pressOnSpace(e: KeyboardEvent & { currentTarget: HTMLElement }) {
  if (e.key !== ' ') return;
  e.preventDefault();
  if (!e.repeat) e.currentTarget.click();
}

/** A link to one of the sidebar's pages, drawn by void-nav-links. */
function PageLink(props: {
  view: Exclude<NavEntry['view'], 'channel'>;
  label: string;
  class?: string;
  active?: boolean;
  onOpen?: () => void;
  icon: JSX.Element;
  children?: JSX.Element;
}) {
  return (
    <a
      class={`sf-sidebar__feed-item${props.class ? ` ${props.class}` : ''}`}
      href={navUrl({ view: props.view }, window.location)}
      title={props.label}
      aria-current={props.active ? 'page' : undefined}
      onClick={(e) => {
        // Leave "open in a new tab" to the browser.
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        props.onOpen?.();
      }}
      onKeyDown={pressOnSpace}
    >
      {props.icon}
      <span class="sf-sidebar__feed-label">{props.label}</span>
      {props.children}
    </a>
  );
}

export function ChannelSidebar(props: SidebarProps) {
  // Pre-compute permissions as memos for SolidJS reactivity.
  // Direct calls like props.can('x') in JSX aren't tracked by the compiler.
  const canCreateChannel = createMemo(() => !props.can || props.can('create_channel'));
  const canCreateInTeam = createMemo(() => canCreateChannel() && (!props.can || props.can('set_channel_team')));
  const canChannelList = createMemo(() => !props.can || props.can('channel_list'));
  const canDmList = createMemo(() => !props.can || props.can('dm_list'));
  const canDmOpen = createMemo(() => !props.can || props.can('dm_open'));
  const [searchTerm, setSearchTerm] = createSignal('');
  const [activeTab, setActiveTab] = createSignal<'channels' | 'dms'>('channels');
  const [collapsedParents, setCollapsedParents] = createSignal<Set<string>>(loadCollapsedParents());

  // Follow the active conversation to its tab once. List updates (a star, say)
  // must not pull the user off the tab they are browsing.
  let tabSyncedFor = '';
  createEffect(
    () => {
      const active = props.activeChannel;
      if (!active) return null;
      const isDm = props.dms.some((d) => d.channel === active);
      const isChannel = props.channels.some((c) => c.name === active);
      if (!isDm && !isChannel) return null;
      return { active, tab: isDm ? ('dms' as const) : ('channels' as const) };
    },
    (target) => {
      if (!target || target.active === tabSyncedFor) return;
      tabSyncedFor = target.active;
      setActiveTab(target.tab);
    },
  );

  // The highlighted conversation row; none while the Latest feed, Decisions, Stats or Storage is shown.
  const selectedChannel = () => (props.latestFeedActive || props.decisionsActive || props.statsActive || props.storageActive ? '' : props.activeChannel);

  // Bring a conversation opened from elsewhere (link, quick switcher, keyboard) into view. One picked in the list
  // was in view already, and its permanent row can be far below the Mentions one: the list stays with the user then.
  let navEl!: HTMLElement;
  let pickedHere = '';
  createEffect(
    () => {
      const name = selectedChannel();
      const listed = props.channels.some((c) => c.name === name) || props.dms.some((d) => d.channel === name);
      return listed ? name : '';
    },
    (name) => {
      const picked = pickedHere;
      pickedHere = '';
      if (!name || name === picked) return;
      // Next frame: its tab is showing by then, and a DM's row has moved to where read ones go.
      const frame = requestAnimationFrame(() => {
        const rows = [...navEl.querySelectorAll('.sf-channel-item[selected], .sf-dm-item[selected]')];
        // The permanent row: the one in Mentions goes away once the channel is read.
        const row = rows.find((el) => !el.closest('[data-section="mentions"]')) ?? rows[0];
        row?.scrollIntoView?.({ block: 'nearest' });
      });
      return () => cancelAnimationFrame(frame);
    },
  );
  onSettled(() => guardTaps(navEl, TAP_CONTROLS));
  const { touchScreen, watch: watchTouchScreen } = createTouchScreen();
  onSettled(watchTouchScreen);

  // Sorting sub-channels: by dragging, or with the row's menu, which a right click or a long press opens too.
  const channelOf = (row: HTMLElement) => props.channels.find((c) => c.name === row.dataset.channel);
  function openRowMenu(row: HTMLElement) {
    const menu = row.querySelector<HTMLElement & { open: boolean }>('.sf-channel__menu');
    if (menu) menu.open = true;
  }
  onSettled(() => {
    const stopDrag = watchRowDrag(navEl, {
      row: SORTABLE,
      controls: 'void-button, .sf-channel__menu',
      siblings: (row) =>
        [...(row.parentElement?.querySelectorAll<HTMLElement>(SORTABLE) ?? [])].filter((r) => r.dataset.sortIn === row.dataset.sortIn),
      onDrop: (row, target, place) => {
        const channel = channelOf(row)?.uuid;
        const beside = channelOf(target)?.uuid;
        if (channel && beside) void props.order?.move(row.dataset.sortIn!, channel, beside, place);
      },
    });
    const stopLongPress = watchLongPress(navEl, SORTABLE, openRowMenu);
    const onContextMenu = (e: MouseEvent) => {
      const target = e.target as HTMLElement | null;
      const row = target?.closest<HTMLElement>(SORTABLE);
      if (e.defaultPrevented || !row || target?.closest('.sf-channel__menu')) return;
      e.preventDefault();
      openRowMenu(row);
    };
    navEl.addEventListener('contextmenu', onContextMenu);
    return () => {
      stopDrag();
      stopLongPress();
      navEl.removeEventListener('contextmenu', onContextMenu);
    };
  });

  function pick(channel: string) {
    if (channel !== selectedChannel()) pickedHere = channel;
    props.onSelectChannel(channel);
  }

  // Opening a channel, from here or by link or quick switcher, opens its team's section.
  createEffect(
    () => {
      const ch = props.channels.find((c) => c.name === selectedChannel());
      return ch ? { ref: ch.uuid ?? ch.name, key: teamKeyOf(ch) } : null;
    },
    (current) => {
      if (current) showSectionOf(current.ref, current.key);
    },
  );

  const unreadMap = createMemo(() => unreadLookup(props.unreads));
  const unreadFor = (channel: string) => unreadMap().get(channel);

  const channelTabUnreads = createMemo(() => {
    let unread = 0;
    let mentions = 0;
    for (const ch of props.channels) {
      const u = unreadFor(ch.name);
      unread += u?.unreadCount ?? 0;
      mentions += u?.mentionCount ?? 0;
    }
    return { unread, mentions };
  });

  const dmTabUnreadCount = createMemo(() => {
    let total = 0;
    for (const dm of props.dms) {
      total += unreadFor(dm.channel)?.unreadCount ?? 0;
    }
    return total;
  });

  // Matches unread.markAllRead()'s targets: joined channels and DMs with unreads or mentions.
  const hasUnread = createMemo(() => {
    const targets = new Set<string>();
    for (const ch of props.channels) if (ch.member) targets.add(ch.name);
    for (const dm of props.dms) targets.add(dm.channel);
    return props.unreads.some(
      (u) => targets.has(u.channel) && (u.unreadCount > 0 || u.mentionCount > 0),
    );
  });

  const userStatus = (username: string) =>
    props.users.find((u) => u.username === username);

  const showTeamSections = createMemo(() => needsTeamSections(props.channels));
  // Every channel has one permanent row: in Starred channels, else in the tree or its team. Mentions lists the
  // channels with mentions a second time, so that no row moves when a mention arrives or is read.
  const mentionedChannels = createMemo(() => rankMentionedChannels(props.channels, unreadMap(), searchTerm()));
  const starredChannels = createMemo(() => rankStarredChannels(props.channels, searchTerm()));
  const remaining = createMemo(() => remainingChannels(props.channels), { equals: sameItems });
  const ownTeams = createMemo(() => ownTeamIds(props.channels, props.myTeams));
  const channelTree = createMemo((last?: ChannelTreeNode[]) =>
    showTeamSections() ? [] : reuseNodes(last, rankChannelTree(buildChannelTree(remaining(), searchTerm()))),
  );

  function toggleParentCollapsed(parentName: string) {
    setCollapsedParents((prev) => {
      const next = new Set(prev);
      if (next.has(parentName)) {
        next.delete(parentName);
      } else {
        next.add(parentName);
      }
      saveCollapsedParents(next);
      return next;
    });
  }

  const listedDms = createMemo(() => {
    const term = searchTerm().toLowerCase();
    const matching = term
      ? props.dms.filter((dm) =>
          dmPeerName(dm, props.currentUsername).toLowerCase().includes(term),
        )
      : props.dms;
    return rankDms(matching, unreadMap(), props.currentUsername);
  });
  const unreadDms = createMemo(() => listedDms().filter((dm) => isUnreadDm(dm, unreadMap())));
  const readDms = createMemo(() => listedDms().filter((dm) => !isUnreadDm(dm, unreadMap())));

  // With a touch screen it is in the row's menu.
  const renderStar = (label: string, channel: string, starred: boolean | undefined) => (
    <Show when={props.onToggleStar && !touchScreen()}>
      <StarButton
        class="sf-channel__star"
        label={label}
        starred={Boolean(starred)}
        onToggle={(next) => props.onToggleStar?.(channel, next)}
      />
    </Show>
  );

  const menuStar = (channel: string, starred: boolean | undefined) =>
    touchScreen() && props.onToggleStar
      ? { starred: Boolean(starred), onToggle: (next: boolean) => props.onToggleStar?.(channel, next) }
      : undefined;

  /** One channel row, the same in every section. */
  const renderChannelRow = (
    ch: Channel,
    opts: { label: string; class?: string; before?: JSX.Element; after?: JSX.Element; siblings?: () => Channel[] },
  ) => {
    const u = () => unreadFor(ch.name);
    const count = () => u()?.unreadCount ?? 0;
    const mentions = () => u()?.mentionCount ?? 0;
    const hasMentions = () => mentions() > 0;
    // Set where the row can be sorted among its siblings.
    const siblings = () => opts.siblings?.() ?? [];
    const sortIn = () => (props.order && ch.uuid && siblings().length > 1 ? ch.parentUuid : undefined);
    const moveTo = (step: -1 | 1) => {
      const target = siblings()[siblings().indexOf(ch) + step]?.uuid;
      const parent = sortIn();
      if (parent && target) void props.order?.move(parent, ch.uuid!, target, step < 0 ? 'before' : 'after');
    };
    const canAddSub = () => Boolean(props.onNewSubChannel && canCreateChannel() && !ch.parentName && !ch.archived);
    const order = () => {
      const parent = sortIn();
      if (!parent) return undefined;
      return {
        canMoveUp: siblings().indexOf(ch) > 0,
        canMoveDown: siblings().indexOf(ch) < siblings().length - 1,
        canReset: (props.order?.childOrder(parent).length ?? 0) > 0,
        onMoveUp: () => moveTo(-1),
        onMoveDown: () => moveTo(1),
        onReset: () => void props.order?.reset(parent),
      };
    };
    return (
      <void-list-item
        class={opts.class ?? 'sf-channel-item'}
        interactive
        data-channel={ch.name}
        data-sort-in={sortIn()}
        aria-label={channelLabelWithName(ch)}
        onPointerEnter={(e) => titleWhenCutOff(e, channelLabelWithName(ch))}
        selected={ch.name === selectedChannel() || undefined}
        aria-current={ch.name === selectedChannel() ? 'page' : undefined}
        ref={voidEvents('void-list-item', {
          'void-click': (e) => {
            if ((e.target as HTMLElement | null)?.closest('.sf-channel__chevron, .sf-channel__add-sub, .sf-channel__menu, .sf-channel__star')) {
              return;
            }
            pick(ch.name);
          },
        })}
      >
        {opts.before}
        <span class="sf-channel__hash">#</span>
        <span
          class={`sf-channel__name${
            ch.member ? '' : ' sf-channel__name--unjoined'
          }${hasMentions() ? ' sf-channel__name--mentioned' : ''}`}
        >
          {opts.label}
        </span>
        <Show when={canAddSub() && !touchScreen()}>
          <void-button
            size="sm"
            variant="ghost"
            class="sf-channel__add-sub"
            aria-label={`New sub-channel in #${ch.name}`}
            title={`New sub-channel in #${ch.name}`}
            ref={[
              symbolOnly,
              stopNativeClick,
              voidEvents('void-button', {
                'void-click': (e) => {
                  e.stopPropagation();
                  props.onNewSubChannel?.(ch);
                },
              }),
            ]}
          >
            +
          </void-button>
        </Show>
        <Show when={sortIn() || (touchScreen() && (props.onToggleStar || canAddSub()))}>
          <RowMenu
            label="Channel actions"
            order={order()}
            star={menuStar(ch.name, ch.starred)}
            onNewSubChannel={touchScreen() && canAddSub() ? () => props.onNewSubChannel?.(ch) : undefined}
          />
        </Show>
        {renderStar(`#${ch.name}`, ch.name, ch.starred)}
        <Show when={count() > mentions()}>
          <void-badge size="sm" color="info" role="status">{count()}</void-badge>
        </Show>
        <Show when={hasMentions()}>
          <void-badge size="sm" color="error" variant="filled" role="status">
            @{mentions()}
          </void-badge>
        </Show>
        {opts.after}
      </void-list-item>
    );
  };

  /** A top-level channel with its sub-channels, the same in the plain list and in a team's section. */
  const renderNode = (node: () => ChannelTreeNode) => {
    // The rows are keyed by it. The sub-channels can change under the row, which stays in place then.
    const ch = untrack(node).channel;
    const children = () => node().children;
    const hasChildren = createMemo(() => children().length > 0);
    const hasActiveChild = createMemo(() =>
      children().some((c) => c.name === selectedChannel()),
    );
    const isExpanded = createMemo(
      () =>
        hasChildren() &&
        (node().autoExpand || hasActiveChild() || !collapsedParents().has(ch.name)),
    );
    const rankedChildren = createMemo(() => rankChildren(children(), props.order?.childOrder), { equals: sameItems });
    const childUnread = createMemo(() => sumUnreads(children(), unreadMap()));

    const chevron = (
      <Show when={hasChildren()}>
        <Chevron
          expanded={isExpanded()}
          label={`sub-channels for #${ch.name}`}
          onToggle={() => toggleParentCollapsed(ch.name)}
        />
      </Show>
    );
    const rollup = (
      <Show when={hasChildren() && !isExpanded()}>
        <UnreadBadge count={childUnread()} where="in sub-channels" />
      </Show>
    );

    return (
      <>
        {/* Top-level rows show the display name or the full name, so an orphaned sub-channel keeps its context. */}
        {renderChannelRow(ch, {
          label: channelLabel(ch),
          get class() {
            return hasChildren() ? 'sf-channel-item sf-channel-item--parent' : 'sf-channel-item';
          },
          before: chevron,
          after: rollup,
        })}
        <Show when={isExpanded()}>
          <For each={rankedChildren()}>
            {(child) =>
              renderChannelRow(child, {
                label: channelShortName(child),
                class: 'sf-channel-item sf-channel-item--child',
                siblings: rankedChildren,
              })
            }
          </For>
        </Show>
      </>
    );
  };

  /** One DM row, the same in both sections. */
  const renderDmRow = (dm: DM) => {
    const other = () => dmPeerName(dm, props.currentUsername);
    const presenceStatus = () => userPresenceStatus(userStatus(other()));
    const dmCount = () => unreadFor(dm.channel)?.unreadCount ?? 0;
    return (
      <void-list-item
        class="sf-dm-item"
        interactive
        onPointerEnter={(e) => titleWhenCutOff(e, other())}
        selected={dm.channel === selectedChannel() || undefined}
        aria-current={dm.channel === selectedChannel() ? 'page' : undefined}
        ref={voidEvents('void-list-item', {
          'void-click': (e) => {
            if ((e.target as HTMLElement | null)?.closest('.sf-channel__menu, .sf-channel__star')) return;
            pick(dm.channel);
          },
        })}
      >
        <void-avatar
          class="sf-dm__avatar"
          color="auto"
          color-key={other()}
          initials={initialsFor(other())}
          alt={other()}
          size="sm"
        />
        <span class={`sf-dm__name${dmCount() > 0 ? ' sf-channel__name--mentioned' : ''}`}>{other()}</span>
        <Show when={touchScreen() && props.onToggleStar}>
          <RowMenu label="DM actions" star={menuStar(dm.channel, dm.starred)} />
        </Show>
        {renderStar(`DM with @${other()}`, dm.channel, dm.starred)}
        <Show when={dmCount() > 0}>
          <void-badge size="sm" color="error" variant="filled" role="status">{dmCount()}</void-badge>
        </Show>
        <void-status-dot status={presenceStatus()} />
      </void-list-item>
    );
  };

  /** Channels listed flat above the others, each with its full name; nothing when there are none. */
  const renderFlatSection = (key: string, heading: string, channels: () => Channel[]) => (
    <Show when={channels().length > 0}>
      <div class="sf-sidebar__section" data-section={key}>
        <div class="sf-sidebar__section-head">
          <h3>{heading}</h3>
        </div>
        <void-list aria-label={heading}>
          <For each={channels()}>{(ch) => renderChannelRow(ch, { label: channelLabel(ch) })}</For>
        </void-list>
      </div>
      <void-divider />
    </Show>
  );

  const renderActionButtons = () => (
    <>
      <Show when={props.onMarkAllRead}>
        {/* aria-disabled, not disabled: the caught-up button keeps its hover hint. */}
        <void-tooltip side="bottom" align="end" class="sf-mark-all-read__tooltip">
          <void-tooltip-trigger>
            <void-button
              size="sm"
              variant="ghost"
              class="sf-mark-all-read"
              aria-label="Mark all as read"
              aria-disabled={!hasUnread() ? 'true' : undefined}
              ref={voidEvents('void-button', {
                'void-click': () => {
                  if (hasUnread()) props.onMarkAllRead?.();
                },
              })}
            >
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M2 12.5l4.5 4.5L17 6.5" />
                <path d="M12 16l1 1L23.5 6.5" />
              </svg>
            </void-button>
          </void-tooltip-trigger>
          <void-tooltip-content>Mark all as read (Shift+Escape)</void-tooltip-content>
        </void-tooltip>
      </Show>
      <Show when={props.onToggleSound}>
        <SoundToggleButton
          enabled={props.soundEnabled ?? true}
          onToggle={() => props.onToggleSound!()}
        />
      </Show>
      <Show when={props.onOpenSettings}>
        <void-button
          size="sm"
          variant="ghost"
          aria-label="Settings"
          title="Settings"
          ref={voidEvents('void-button', { 'void-click': () => props.onOpenSettings?.() })}
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
        </void-button>
      </Show>
    </>
  );

  const renderSearchInput = () => (
    <void-input
      type="search"
      size="sm"
      placeholder="Filter channels"
      aria-label="Filter channels"
      value={searchTerm()}
      ref={voidEvents('void-input', { 'void-input': (e) => setSearchTerm(e.detail.value) })}
    />
  );

  return (
    <nav ref={(el) => (navEl = el)} class="sf-sidebar" aria-label="Chat channels and direct messages">
      <void-stack gap="tight">
        <div class="sf-sidebar__top">
          <Show when={!props.hideTitle || props.onMarkAllRead || props.onToggleSound || props.onOpenSettings}>
            <div class="sf-sidebar__head">
              <Show when={!props.hideTitle}>
                <span class="sf-sidebar__title">Chat</span>
              </Show>
              {renderActionButtons()}
            </div>
          </Show>
          {renderSearchInput()}
        </div>

        <Show when={props.onOpenLatestFeed || props.onOpenDecisions || props.onOpenSearch}>
          {/* Every nav icon here and in the stats list spans x 4 to 20 of its viewBox, so the labels keep an even distance. */}
          <void-nav-links class="sf-sidebar__feed" orientation="vertical">
            <Show when={props.onOpenDecisions}>
              <PageLink
                view="decisions"
                label="Decisions"
                class="sf-sidebar__decisions-item"
                active={props.decisionsActive}
                onOpen={props.onOpenDecisions}
                icon={
                  <svg class="sf-sidebar__feed-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="4" y="4" width="16" height="16" rx="2" />
                    <path d="M8.5 12.5l2.5 2.5 4.5-5.5" />
                  </svg>
                }
              >
                <Show when={(props.decisionsCount ?? 0) > 0}>
                  <void-badge class="sf-sidebar__decisions-count" size="sm" color="error" variant="filled" role="status">
                    {props.decisionsCount}
                  </void-badge>
                </Show>
              </PageLink>
            </Show>
            <Show when={props.onOpenSearch}>
              {/* It opens a dialog, not a page: a button, as the only links void-nav-links draws are its <a> children. */}
              <a
                class="sf-sidebar__feed-item sf-sidebar__search-item"
                role="button"
                tabindex="0"
                title="Search messages"
                aria-haspopup="dialog"
                onClick={() => props.onOpenSearch?.()}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.repeat) e.currentTarget.click();
                  else pressOnSpace(e);
                }}
              >
                <svg class="sf-sidebar__feed-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <circle cx="11" cy="11" r="7" />
                  <path d="M20 20l-4.05-4.05" />
                </svg>
                <span class="sf-sidebar__feed-label">Search messages</span>
              </a>
            </Show>
            <Show when={props.onOpenLatestFeed}>
              <PageLink
                view="feed"
                label="Latest feed"
                active={props.latestFeedActive}
                onOpen={props.onOpenLatestFeed}
                icon={
                  <svg class="sf-sidebar__feed-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M4 6h16M4 12h16M4 18h16" />
                  </svg>
                }
              />
            </Show>
          </void-nav-links>
        </Show>

        <void-tabs
          class="sf-sidebar__tabs"
          size="lg"
          activation="auto"
          value={activeTab()}
          ref={voidEvents('void-tabs', {
            'void-change': (e) => {
              const val = e.detail?.value;
              if (val === 'channels' || val === 'dms') setActiveTab(val);
            },
          })}
        >
          <void-tabs-list>
            <void-tabs-trigger value="channels">
              <span>Channels</span>
              <Show when={activeTab() !== 'channels' && channelTabUnreads().mentions > 0}>
                <void-badge size="sm" color="error" variant="filled" role="status">
                  {mentionCount(channelTabUnreads().mentions)}
                </void-badge>
              </Show>
              <Show when={activeTab() !== 'channels' && channelTabUnreads().mentions === 0 && channelTabUnreads().unread > 0}>
                <void-badge size="sm" color="info" role="status">
                  {tabCount(channelTabUnreads().unread)}
                </void-badge>
              </Show>
            </void-tabs-trigger>
            <Show when={canDmList()}>
              <void-tabs-trigger value="dms">
                <span>DMs</span>
                <Show when={activeTab() !== 'dms' && dmTabUnreadCount() > 0}>
                  <void-badge size="sm" color="error" variant="filled" role="status">
                    {tabCount(dmTabUnreadCount())}
                  </void-badge>
                </Show>
              </void-tabs-trigger>
            </Show>
          </void-tabs-list>

          <void-tabs-content value="channels">
            <div class="sf-sidebar__panel">
              <Show when={props.order?.failed()}>
                <div class="sf-sidebar__order-error">
                  <void-alert color="error">
                    <void-alert-description>Could not save channel order.</void-alert-description>
                    <void-alert-close>
                      <button type="button" aria-label="Dismiss" onClick={() => props.order?.dismissFailure()}></button>
                    </void-alert-close>
                  </void-alert>
                </div>
              </Show>
              <Show when={canCreateChannel()}>
                <div class="sf-sidebar__tab-action">
                  <void-button
                    size="sm"
                    variant="ghost"
                    class="sf-sidebar__new-btn"
                    aria-label="New channel"
                    title="New channel"
                    ref={voidEvents('void-button', { 'void-click': () => props.onNewChannel?.() })}
                  >
                    + New channel
                  </void-button>
                </div>
              </Show>
              <Show when={canChannelList()}>
                {renderFlatSection('mentions', 'Mentions', mentionedChannels)}
                {renderFlatSection('starred', 'Starred channels', starredChannels)}
              </Show>
              <Show
                when={canChannelList()}
                fallback={<div class="sf-muted">No channel access</div>}
              >
                <Show
                  when={showTeamSections()}
                  fallback={
                    <div class="sf-sidebar__section" data-section="channels">
                      <div class="sf-sidebar__section-head">
                        <h3>Channels</h3>
                      </div>
                      <void-list aria-label="Channels">
                        <For each={channelTree()} keyed={(n) => n.channel}>{renderNode}</For>
                      </void-list>
                    </div>
                  }
                >
                  <TeamSections
                    channels={remaining()}
                    ownTeams={ownTeams()}
                    unreads={unreadMap()}
                    activeChannel={selectedChannel()}
                    searchTerm={searchTerm()}
                    renderNode={renderNode}
                    onNewChannel={canCreateInTeam() ? props.onNewTeamChannel : undefined}
                  />
                </Show>
              </Show>
            </div>
          </void-tabs-content>

          <Show when={canDmList()}>
            <void-tabs-content value="dms">
              <div class="sf-sidebar__panel">
                <Show when={props.onNewDM && canDmOpen()}>
                  <div class="sf-sidebar__tab-action">
                    <void-button
                      size="sm"
                      variant="ghost"
                      class="sf-sidebar__new-btn sf-sidebar__new-btn--dm"
                      aria-label="New DM"
                      title="New DM"
                      ref={voidEvents('void-button', { 'void-click': () => props.onNewDM?.() })}
                    >
                      + New DM
                    </void-button>
                  </div>
                </Show>
                <Show when={unreadDms().length > 0}>
                  <div class="sf-sidebar__section" data-section="unread-dms">
                    <div class="sf-sidebar__section-head sf-sidebar__section-head--dms">
                      <h3>Unread</h3>
                    </div>
                    <void-list aria-label="Unread direct messages">
                      <For each={unreadDms()}>{renderDmRow}</For>
                    </void-list>
                  </div>
                  <void-divider />
                </Show>
                <div class="sf-sidebar__section" data-section="dms">
                  <div class="sf-sidebar__section-head sf-sidebar__section-head--dms">
                    <h3>Direct messages</h3>
                  </div>
                  <void-list aria-label="Direct messages">
                    <For each={readDms()}>{renderDmRow}</For>
                  </void-list>
                </div>
              </div>
            </void-tabs-content>
          </Show>
        </void-tabs>

        <Show when={props.onOpenStats || props.onOpenStorage}>
          <void-nav-links class="sf-sidebar__stats" orientation="vertical">
            <Show when={props.onOpenStats}>
              <PageLink
                view="stats"
                label="Stats"
                class="sf-sidebar__stats-item"
                active={props.statsActive}
                onOpen={props.onOpenStats}
                icon={
                  <svg class="sf-sidebar__feed-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M4 20v-6M12 20V4M20 20v-10" />
                  </svg>
                }
              />
            </Show>
            <Show when={props.onOpenStorage}>
              <PageLink
                view="storage"
                label="Storage"
                class="sf-sidebar__storage-item"
                active={props.storageActive}
                onOpen={props.onOpenStorage}
                icon={
                  <svg class="sf-sidebar__feed-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <ellipse cx="12" cy="5" rx="8" ry="3" />
                    <path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3" />
                  </svg>
                }
              />
            </Show>
          </void-nav-links>
        </Show>
      </void-stack>
    </nav>
  );
}
