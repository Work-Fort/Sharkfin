// SPDX-License-Identifier: Apache-2.0
import { createSignal, createMemo, For, Show } from 'solid-js';
import type { Channel, DM, UnreadCount, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';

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
  onJoinChannel?: (channel: string) => void;
  can?: (permission: string) => boolean;
}

export function ChannelSidebar(props: SidebarProps) {
  // Pre-compute permissions as memos for SolidJS reactivity.
  // Direct calls like props.can('x') in JSX aren't tracked by the compiler.
  const canCreateChannel = createMemo(() => !props.can || props.can('create_channel'));
  const canChannelList = createMemo(() => !props.can || props.can('channel_list'));
  const canJoinChannel = createMemo(() => !props.can || props.can('join_channel'));
  const canDmList = createMemo(() => !props.can || props.can('dm_list'));
  const canDmOpen = createMemo(() => !props.can || props.can('dm_open'));
  const [searchTerm, setSearchTerm] = createSignal('');

  const unreadFor = (channel: string) =>
    props.unreads.find((u) => u.channel === channel);

  const userStatus = (username: string) =>
    props.users.find((u) => u.username === username);

  const filteredChannels = () => {
    const term = searchTerm().toLowerCase();
    if (!term) return props.channels;
    return props.channels.filter((ch) => ch.name.toLowerCase().includes(term));
  };

  const filteredDms = () => {
    const term = searchTerm().toLowerCase();
    if (!term) return props.dms;
    return props.dms.filter((dm) => {
      const other = dm.participants.find((p) => p !== props.currentUsername) ?? dm.participants[0];
      return other.toLowerCase().includes(term);
    });
  };

  return (
    <nav class="sf-sidebar" aria-label="Sharkfin channels and direct messages">
      <void-stack gap="inside">
        <div class="sf-sidebar__head">
          <span class="sf-sidebar__title">Sharkfin</span>
          <void-spacer />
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
        </div>

        <void-input
          type="search"
          size="sm"
          placeholder="Search conversations…"
          aria-label="Search conversations"
          value={searchTerm()}
          on:void-input={(e: CustomEvent<{ value: string }>) => setSearchTerm(e.detail.value)}
        />

        <void-section gap="inside">
          <div class="sf-sidebar__section-head">
            <h3>Channels</h3>
          </div>
          <Show
            when={canChannelList()}
            fallback={<div class="sf-muted">No channel access</div>}
          >
            <void-list>
              <For each={filteredChannels()}>
                {(ch) => {
                  const count = () => unreadFor(ch.name)?.unreadCount ?? 0;
                  return (
                    <void-list-item
                      interactive
                      title={`#${ch.name}`}
                      selected={ch.name === props.activeChannel || undefined}
                      on:void-click={() => {
                        if (ch.member || ch.public) {
                          props.onSelectChannel(ch.name);
                        } else if (canJoinChannel()) {
                          props.onJoinChannel?.(ch.name);
                        }
                      }}
                    >
                      <span class="sf-channel__hash">#</span>
                      <span class={ch.member ? 'sf-channel__name' : 'sf-channel__name sf-channel__name--unjoined'}>
                        {ch.name}
                      </span>
                      <void-spacer />
                      <Show when={count() > 0}>
                        <void-badge size="sm" color="info" role="status">{count()}</void-badge>
                      </Show>
                    </void-list-item>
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
                  const other = () => dm.participants.find((p) => p !== props.currentUsername) ?? dm.participants[0];
                  const status = () => userStatus(other());
                  const presenceStatus = (): 'online' | 'away' | 'offline' => {
                    const s = status();
                    if (!s?.online) return 'offline';
                    return s.state === 'idle' ? 'away' : 'online';
                  };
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
                      <span class="sf-dm__name">{other()}</span>
                      <void-spacer />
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
