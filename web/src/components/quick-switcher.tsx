// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel, DM, UnreadCount, User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { compareNames } from '../lib/channel-rank';
import { channelLabel } from '../lib/channel-tree';
import { dmPeerName, userPresenceStatus } from '../lib/dm';
import { domEvent, voidEvents } from '../lib/void-events';
import { StarIcon } from './star-icon';

interface QuickSwitcherProps {
  open: boolean;
  channels: Channel[];
  dms: DM[];
  unreads: UnreadCount[];
  users: User[];
  activeChannel: string;
  currentUsername: string;
  onSelect: (channel: string) => void;
  onClose: () => void;
}

export interface SwitcherItem {
  kind: 'channel' | 'dm';
  channel: string;
  label: string;
  /** The channel's name, when the label is its display name. */
  address?: string;
  member: boolean;
  starred: boolean;
  unreadCount: number;
  mentionCount: number;
  presence?: 'online' | 'away' | 'offline';
}

export function QuickSwitcher(props: QuickSwitcherProps) {
  let inputEl: (HTMLElement & { focus?: () => void; shadowRoot?: ShadowRoot | null }) | undefined;
  let listEl: HTMLElement | undefined;
  const [query, setQuery] = createSignal('');
  const [selectedIndex, setSelectedIndex] = createSignal(0);

  const unreadMap = createMemo(() => {
    const map = new Map<string, UnreadCount>();
    for (const u of props.unreads) map.set(u.channel, u);
    return map;
  });

  const userMap = createMemo(() => {
    const map = new Map<string, User>();
    for (const u of props.users) map.set(u.username, u);
    return map;
  });

  const items = createMemo<SwitcherItem[]>(() => {
    const q = query().trim().toLowerCase();
    const uMap = unreadMap();
    const users = userMap();

    const raw: SwitcherItem[] = [
      ...props.channels.map((ch) => {
        const u = uMap.get(ch.name);
        return {
          kind: 'channel' as const,
          channel: ch.name,
          label: channelLabel(ch),
          address: channelLabel(ch) === ch.name ? undefined : ch.name,
          member: ch.member,
          starred: Boolean(ch.starred),
          unreadCount: u?.unreadCount ?? 0,
          mentionCount: u?.mentionCount ?? 0,
        };
      }),
      ...props.dms.map((dm) => {
        const peer = dmPeerName(dm, props.currentUsername);
        const u = uMap.get(dm.channel);
        return {
          kind: 'dm' as const,
          channel: dm.channel,
          label: peer,
          member: true,
          starred: Boolean(dm.starred),
          unreadCount: u?.unreadCount ?? 0,
          mentionCount: u?.mentionCount ?? 0,
          presence: userPresenceStatus(users.get(peer)),
        };
      }),
    ];

    const score = (item: SwitcherItem): number => {
      const name = item.label.toLowerCase();
      if (q) {
        const names = item.address ? [name, item.address.toLowerCase()] : [name];
        if (names.some((n) => n === q)) return 0;
        if (names.some((n) => n.startsWith(q))) return 1;
        if (names.some((n) => n.includes(q))) return 2;
        return 999;
      }
      if (item.mentionCount > 0) return 0;
      if (item.starred) return 1;
      if (item.unreadCount > 0) return 2;
      if (item.channel === props.activeChannel || item.member) return 3;
      return 4;
    };

    return raw
      .filter((item) => !q || item.label.toLowerCase().includes(q) || item.channel.toLowerCase().includes(q))
      .sort((a, b) => {
        const sa = score(a);
        const sb = score(b);
        if (sa !== sb) return sa - sb;
        return compareNames(a.label, b.label);
      });
  });

  const focusInput = () => {
    const inner =
      (inputEl?.shadowRoot?.querySelector('input') as HTMLInputElement | null) ??
      (inputEl?.querySelector('input') as HTMLInputElement | null);
    if (inner) {
      inner.focus();
    } else {
      inputEl?.focus?.();
    }
  };

  createEffect(
    () => props.open,
    (open) => {
      if (!open) return;
      setQuery('');
      setSelectedIndex(0);
      queueMicrotask(focusInput);
      const rafId = typeof requestAnimationFrame === 'function' ? requestAnimationFrame(focusInput) : 0;
      const timerId = setTimeout(focusInput, 50);
      return () => {
        if (rafId && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId);
        clearTimeout(timerId);
      };
    },
  );

  // Keep the selection inside the (possibly shrunken) result list.
  createEffect(
    () => ({ len: items().length, index: selectedIndex() }),
    ({ len, index }) => {
      if (len === 0) {
        if (index !== 0) setSelectedIndex(0);
      } else if (index >= len) {
        setSelectedIndex(len - 1);
      }
    },
  );

  function choose(item: SwitcherItem) {
    setQuery('');
    props.onSelect(item.channel);
    props.onClose();
  }

  function moveSelection(index: number) {
    setSelectedIndex(index);
    listEl?.children[index]?.scrollIntoView?.({ block: 'nearest' });
  }

  // Typing and reopening select the first row, but the list keeps its scroll position.
  function scrollToTop() {
    if (listEl) listEl.scrollTop = 0;
  }

  function handleKeyDown(e: KeyboardEvent) {
    const list = items();
    if ((e.target as Element | null)?.closest?.('void-list-item')) {
      // A focused row is a button that presses itself; the arrow keys go back to the input.
      if (e.key === 'Enter') return;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') focusInput();
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (list.length > 0) moveSelection((selectedIndex() + 1) % list.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (list.length > 0) moveSelection((selectedIndex() - 1 + list.length) % list.length);
    } else if (e.key === 'Enter' && list.length > 0) {
      e.preventDefault();
      choose(list[selectedIndex()] ?? list[0]);
    }
  }

  return (
    <void-dialog
      size="sm"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', {
        'void-open': () => {
          focusInput();
          scrollToTop();
        },
        'void-close': () => props.onClose(),
      })}
    >
      <void-dialog-title>Jump to Conversation</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside" onKeyDown={handleKeyDown}>
          <void-input
            ref={[
              (el) => {
                inputEl = el;
              },
              voidEvents('void-input', {
                'void-input': (e) => {
                  setQuery(e.detail.value ?? '');
                  setSelectedIndex(0);
                  scrollToTop();
                },
              }),
            ]}
            type="search"
            size="sm"
            placeholder="Jump to channel or DM…"
            aria-label="Jump to channel or DM"
            value={query()}
          />
          <Show
            when={items().length > 0}
            fallback={
              <void-empty size="sm">
                <h3>No matches</h3>
                <p>Try a different channel or username.</p>
              </void-empty>
            }
          >
            <void-list ref={(el: HTMLElement) => { listEl = el; }} class="sf-quick-switcher__list" aria-label="Jump to Conversation">
              <For each={items()}>
                {(item, idx) => (
                  <void-list-item
                    interactive
                    selected={idx() === selectedIndex() || undefined}
                    ref={[
                      voidEvents('void-list-item', { 'void-click': () => choose(item) }),
                      domEvent('focusin', () => setSelectedIndex(idx())),
                    ]}
                  >
                    <Show
                      when={item.kind === 'dm'}
                      fallback={<span class="sf-channel__hash">#</span>}
                    >
                      <void-avatar
                        color="auto"
                        color-key={item.label}
                        class="sf-dm__avatar"
                        color="auto"
                        color-key={item.label}
                        initials={initialsFor(item.label)}
                        alt={item.label}
                        size="sm"
                      />
                    </Show>
                    <span class={item.member ? 'sf-picker__name' : 'sf-picker__name sf-channel__name--unjoined'}>
                      {item.label}
                    </span>
                    <Show when={item.address}>
                      <span class="sf-autocomplete__desc">#{item.address}</span>
                    </Show>
                    <Show when={item.starred}>
                      <StarIcon class="sf-star--on" filled />
                      <span class="sf-visually-hidden">Starred</span>
                    </Show>
                    <Show when={item.unreadCount > item.mentionCount}>
                      <void-badge size="sm" color="info">{item.unreadCount}</void-badge>
                    </Show>
                    <Show when={item.mentionCount > 0}>
                      <void-badge size="sm" color="error" variant="filled">@{item.mentionCount}</void-badge>
                    </Show>
                    <Show when={item.presence}>
                      {(status) => <void-status-dot status={status()} />}
                    </Show>
                  </void-list-item>
                )}
              </For>
            </void-list>
          </Show>
        </void-stack>
      </void-dialog-body>
    </void-dialog>
  );
}
