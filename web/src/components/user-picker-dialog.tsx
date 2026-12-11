// SPDX-License-Identifier: Apache-2.0
import { createSignal, For, Show } from 'solid-js';
import type { User } from '@workfort/sharkfin-client';
import { initialsFor } from '../lib/date';

interface UserPickerDialogProps {
  title: string;
  users: User[];
  open: boolean;
  exclude?: string;
  onSelect: (username: string) => void;
  onClose: () => void;
}

function presenceStatus(user: User): 'online' | 'away' | 'offline' {
  if (!user.online) return 'offline';
  return user.state === 'idle' ? 'away' : 'online';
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
    <void-dialog size="sm" open={props.open || undefined} on:void-close={handleClose}>
      <void-dialog-title>{props.title}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <void-input
            type="search"
            size="sm"
            placeholder="Filter users..."
            aria-label="Filter users"
            value={query()}
            on:void-input={(e: CustomEvent<{ value: string }>) => setQuery(e.detail.value)}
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
            <void-list dividers>
              <For each={filtered()}>
                {(u) => (
                  <void-list-item
                    interactive
                    on:void-click={() => handleSelect(u.username)}
                  >
                    <void-avatar
                      size="sm"
                      initials={initialsFor(u.username)}
                      alt={u.username}
                    />
                    <span class="sf-picker__name">{u.username}</span>
                    <Show when={u.type && u.type !== 'user'}>
                      <void-badge size="sm" variant="outline" color="info">{u.type}</void-badge>
                    </Show>
                    <void-spacer />
                    <void-status-dot status={presenceStatus(u)} />
                  </void-list-item>
                )}
              </For>
            </void-list>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" on:void-click={handleClose}>Cancel</void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
