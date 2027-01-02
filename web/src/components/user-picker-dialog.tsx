// SPDX-License-Identifier: Apache-2.0
import { createSignal, For, Show } from 'solid-js';
import type { User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';
import { userPresenceStatus } from '../lib/dm';
import { IdentityBadge } from './identity-badge';
import { voidEvents } from '../lib/void-events';

interface UserPickerDialogProps {
  title: string;
  users: User[];
  open: boolean;
  exclude?: string;
  onSelect: (username: string) => void;
  onClose: () => void;
}

export function UserPickerDialog(props: UserPickerDialogProps) {
  const [query, setQuery] = createSignal('');

  const filtered = () => {
    const q = query().trim().toLowerCase();
    return props.users.filter((u) => {
      if (props.exclude && u.username === props.exclude) return false;
      if (!q) return true;
      return u.username.toLowerCase().includes(q);
    });
  };

  function handleSelect(username: string) {
    setQuery('');
    props.onSelect(username);
  }

  function handleClose() {
    setQuery('');
    props.onClose();
  }

  return (
    <void-dialog size="sm" open={props.open || undefined} ref={voidEvents('void-dialog', { 'void-close': handleClose })}>
      <void-dialog-title>{props.title}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <void-input
            type="search"
            size="sm"
            placeholder="Filter users..."
            aria-label="Filter users"
            value={query()}
            ref={voidEvents('void-input', { 'void-input': (e) => setQuery(e.detail.value) })}
          />
          <Show
            when={filtered().length > 0}
            fallback={
              <void-empty size="sm">
                <h3>No matching users</h3>
                <p>Try another filter.</p>
              </void-empty>
            }
          >
            <void-list dividers aria-label={props.title}>
              <For each={filtered()}>
                {(u) => (
                  <void-list-item
                    interactive
                    ref={voidEvents('void-list-item', { 'void-click': () => handleSelect(u.username) })}
                  >
                    <void-avatar
                      color="auto"
                      color-key={u.username}
                      size="sm"
                      color="auto"
                      color-key={u.username}
                      initials={initialsFor(u.username)}
                      alt={u.username}
                    />
                    <span class="sf-picker__name">{u.username}</span>
                    <IdentityBadge type={u.type} />
                    <void-status-dot status={userPresenceStatus(u)} />
                  </void-list-item>
                )}
              </For>
            </void-list>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': handleClose })}>Cancel</void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
