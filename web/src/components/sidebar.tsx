// SPDX-License-Identifier: Apache-2.0
import { createSignal, createMemo, For, Show } from 'solid-js';
import type { Channel, DM, UnreadCount, User } from '@workfort/sharkfin-client';
import {
  buildChannelTree,
  channelShortName,
  loadCollapsedParents,
  rollupSubchannelUnreads,
  saveCollapsedParents,
} from '../lib/channel-tree';
import { initialsFor } from '../lib/date';
import { dmPeerName, userPresenceStatus } from '../lib/dm';
import { SoundToggleButton } from './sound-toggle';

interface SidebarProps {
  channels: Channel[];
  dms: DM[];
  unreads: UnreadCount[];
  users: User[];
  activeChannel: string;
  onSelectChannel: (channel: string) => void;
  currentUsername: string;
  onNewDM?: () => void;
  onNewChannel?: () => void;
  onNewSubChannel?: (parent: Channel) => void;
  onJoinChannel?: (channel: string) => void;
  onOpenSettings?: () => void;
  soundEnabled?: boolean;
  onToggleSound?: () => void;
  can?: (permission: string) => boolean;
  hideTitle?: boolean;
}

export function ChannelSidebar(props: SidebarProps) {
  // Pre-compute permissions as memos for SolidJS reactivity.
  // Direct calls like props.can('x') in JSX aren't tracked by the compiler.
  const canCreateChannel = createMemo(() => !props.can || props.can('create_channel'));
  const canChannelList = createMemo(() => !props.can || props.can('channel_list'));
  const canJoinChannel = createMemo(() => !props.can || props.can('join_channel'));
  const canDmList = createMemo(() => !props.can || props.can('dm_list'));
  const canDmOpen = createMemo(() => !props.can || props.can('dm_open'));
  const canManageSettings = createMemo(() => Boolean(props.onOpenSettings && props.can?.('manage_roles')));
  const [searchTerm, setSearchTerm] = createSignal('');
  const [collapsedParents, setCollapsedParents] = createSignal<Set<string>>(loadCollapsedParents());

  const unreadFor = (channel: string) =>
    props.unreads.find((u) => u.channel === channel);

  const userStatus = (username: string) =>
    props.users.find((u) => u.username === username);

  const channelTree = createMemo(() => buildChannelTree(props.channels, searchTerm()));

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

  function handleSelectOrJoin(ch: Channel) {
    if (ch.member || ch.public) {
      props.onSelectChannel(ch.name);
    } else if (canJoinChannel()) {
      props.onJoinChannel?.(ch.name);
    }
  }

  const filteredDms = () => {
    const term = searchTerm().toLowerCase();
    if (!term) return props.dms;
    return props.dms.filter((dm) =>
      dmPeerName(dm, props.currentUsername).toLowerCase().includes(term),
    );
  };

  const renderActionButtons = () => (
    <>
      <Show when={props.onToggleSound}>
        <SoundToggleButton
          enabled={props.soundEnabled ?? true}
          onToggle={() => props.onToggleSound!()}
        />
      </Show>
      <Show when={canManageSettings()}>
        <void-button
          size="sm"
          variant="ghost"
          aria-label="Server settings"
          title="Server settings"
          on:void-click={() => props.onOpenSettings!()}
        >
          <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
        </void-button>
      </Show>
      <Show when={canCreateChannel()}>
        <void-button
          size="sm"
          variant="ghost"
          aria-label="New channel"
          title="New channel"
          on:void-click={() => props.onNewChannel?.()}
        >
          +
        </void-button>
      </Show>
    </>
  );

  const renderSearchInput = (compact?: boolean) => (
    <void-input
      class={compact ? 'sf-sidebar__search' : undefined}
      type="search"
      size="sm"
      placeholder="Search conversations…"
      aria-label="Search conversations"
      value={searchTerm()}
      on:void-input={(e: CustomEvent<{ value: string }>) => setSearchTerm(e.detail.value)}
    />
  );

  return (
    <nav class="sf-sidebar" aria-label="Sharkfin channels and direct messages">
      <void-stack gap="inside">
        <Show
          when={!props.hideTitle}
          fallback={
            <div class="sf-sidebar__head sf-sidebar__head--compact">
              {renderSearchInput(true)}
              {renderActionButtons()}
            </div>
          }
        >
          <div class="sf-sidebar__head">
            <span class="sf-sidebar__title">Sharkfin</span>
            <void-spacer />
            {renderActionButtons()}
          </div>

          {renderSearchInput(false)}
        </Show>

        <void-section gap="inside">
          <div class="sf-sidebar__section-head">
            <h3>Channels</h3>
          </div>
          <Show
            when={canChannelList()}
            fallback={<div class="sf-muted">No channel access</div>}
          >
            <void-list>
              <For each={channelTree()}>
                {(node) => {
                  const ch = node.channel;
                  const u = () => unreadFor(ch.name);
                  const count = () => u()?.unreadCount ?? 0;
                  const mentions = () => u()?.mentionCount ?? 0;
                  const hasMentions = () => mentions() > 0;
                  const hasChildren = () => node.children.length > 0;
                  const hasActiveChild = createMemo(() =>
                    node.children.some((c) => c.name === props.activeChannel),
                  );
                  const isExpanded = createMemo(
                    () =>
                      hasChildren() &&
                      (node.autoExpand || hasActiveChild() || !collapsedParents().has(ch.name)),
                  );
                  const childRollup = createMemo(() =>
                    rollupSubchannelUnreads(node.children, props.unreads),
                  );

                  return (
                    <>
                      <void-list-item
                        class="sf-channel-item"
                        interactive
                        title={`#${ch.name}`}
                        selected={ch.name === props.activeChannel || undefined}
                        on:void-click={(e: Event) => {
                          if ((e.target as HTMLElement | null)?.closest('.sf-channel__chevron, .sf-channel__add-sub')) {
                            return;
                          }
                          handleSelectOrJoin(ch);
                        }}
                      >
                        <Show when={hasChildren()}>
                          <void-button
                            size="sm"
                            variant="ghost"
                            class="sf-channel__chevron"
                            aria-expanded={isExpanded() ? 'true' : 'false'}
                            aria-label={`${isExpanded() ? 'Collapse' : 'Expand'} sub-channels for #${ch.name}`}
                            on:void-click={(e: Event) => {
                              e.stopPropagation();
                              toggleParentCollapsed(ch.name);
                            }}
                          >
                            {isExpanded() ? '▾' : '▸'}
                          </void-button>
                        </Show>
                        <span class="sf-channel__hash">#</span>
                        <span
                          title={`#${ch.name}`}
                          class={`sf-channel__name${
                            ch.member ? '' : ' sf-channel__name--unjoined'
                          }${hasMentions() ? ' sf-channel__name--mentioned' : ''}`}
                        >
                          {ch.parentName ? channelShortName(ch) : ch.name}
                        </span>
                        <void-spacer />
                        <Show when={props.onNewSubChannel && canCreateChannel() && !ch.parentName && !ch.archived}>
                          <void-button
                            size="sm"
                            variant="ghost"
                            class="sf-channel__add-sub"
                            aria-label={`New sub-channel in #${ch.name}`}
                            title={`New sub-channel in #${ch.name}`}
                            on:void-click={(e: Event) => {
                              e.stopPropagation();
                              props.onNewSubChannel?.(ch);
                            }}
                          >
                            +
                          </void-button>
                        </Show>
                        <Show when={count() > mentions()}>
                          <void-badge size="sm" color="info" role="status">{count()}</void-badge>
                        </Show>
                        <Show when={hasMentions()}>
                          <void-badge size="sm" color="error" variant="filled" role="status">
                            @{mentions()}
                          </void-badge>
                        </Show>
                        <Show when={hasChildren() && !isExpanded() && childRollup().mentionCount > 0}>
                          <void-badge
                            size="sm"
                            color="error"
                            variant="outline"
                            role="status"
                            title="Mentions in sub-channels"
                          >
                            @{childRollup().mentionCount}
                          </void-badge>
                        </Show>
                        <Show
                          when={
                            hasChildren() &&
                            !isExpanded() &&
                            childRollup().mentionCount === 0 &&
                            childRollup().unreadCount > 0
                          }
                        >
                          <void-badge
                            size="sm"
                            color="info"
                            variant="outline"
                            role="status"
                            title="Unread in sub-channels"
                          >
                            {childRollup().unreadCount}
                          </void-badge>
                        </Show>
                      </void-list-item>
                      <Show when={isExpanded()}>
                        <For each={node.children}>
                          {(child) => {
                            const cu = () => unreadFor(child.name);
                            const cCount = () => cu()?.unreadCount ?? 0;
                            const cMentions = () => cu()?.mentionCount ?? 0;
                            const cHasMentions = () => cMentions() > 0;
                            return (
                              <void-list-item
                                class="sf-channel-item sf-channel-item--child"
                                interactive
                                title={`#${child.name}`}
                                selected={child.name === props.activeChannel || undefined}
                                on:void-click={() => handleSelectOrJoin(child)}
                              >
                                <span class="sf-channel__hash">#</span>
                                <span
                                  title={`#${child.name}`}
                                  class={`sf-channel__name${
                                    child.member ? '' : ' sf-channel__name--unjoined'
                                  }${cHasMentions() ? ' sf-channel__name--mentioned' : ''}`}
                                >
                                  {channelShortName(child)}
                                </span>
                                <void-spacer />
                                <Show when={cCount() > cMentions()}>
                                  <void-badge size="sm" color="info" role="status">{cCount()}</void-badge>
                                </Show>
                                <Show when={cHasMentions()}>
                                  <void-badge size="sm" color="error" variant="filled" role="status">
                                    @{cMentions()}
                                  </void-badge>
                                </Show>
                              </void-list-item>
                            );
                          }}
                        </For>
                      </Show>
                    </>
                  );
                }}
              </For>
            </void-list>
          </Show>
        </void-section>

        <Show when={canDmList()}>
          <void-section gap="inside">
            <div class="sf-sidebar__section-head">
              <h3>Direct Messages</h3>
              <void-spacer />
              <Show when={props.onNewDM && canDmOpen()}>
                <void-button
                  size="sm"
                  variant="ghost"
                  aria-label="New DM"
                  title="New DM"
                  on:void-click={() => props.onNewDM!()}
                >
                  +
                </void-button>
              </Show>
            </div>
            <void-list>
              <For each={filteredDms()}>
                {(dm) => {
                  const other = () => dmPeerName(dm, props.currentUsername);
                  const presenceStatus = () => userPresenceStatus(userStatus(other()));
                  const dmCount = () => unreadFor(dm.channel)?.unreadCount ?? 0;
                  return (
                    <void-list-item
                      interactive
                      selected={dm.channel === props.activeChannel || undefined}
                      on:void-click={() => props.onSelectChannel(dm.channel)}
                    >
                      <void-avatar
                        class="sf-dm__avatar"
                        initials={initialsFor(other())}
                        alt={other()}
                        size="sm"
                      />
                      <span class={`sf-dm__name${dmCount() > 0 ? ' sf-channel__name--mentioned' : ''}`}>{other()}</span>
                      <void-spacer />
                      <Show when={dmCount() > 0}>
                        <void-badge size="sm" color="error" variant="filled" role="status">{dmCount()}</void-badge>
                      </Show>
                      <void-status-dot status={presenceStatus()} />
                    </void-list-item>
                  );
                }}
              </For>
            </void-list>
          </void-section>
        </Show>
      </void-stack>
    </nav>
  );
}
