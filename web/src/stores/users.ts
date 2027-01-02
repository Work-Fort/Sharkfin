// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup, untrack } from 'solid-js';
import type { SharkfinClient, User, PresenceUpdate, UserProfileUpdated, UserUpdated } from '@workfort/sharkfin-client';

export function createUserStore(client: SharkfinClient) {
  const [users, setUsers] = createSignal<User[]>([]);

  // One request at a time. Calls during a request share a single one after it,
  // as its answer may predate them.
  let loading = false;
  let stale = false;
  let disposed = false;
  const refresh = () => {
    if (disposed) return;
    if (loading) {
      stale = true;
      return;
    }
    loading = true;
    client
      .users()
      .then((list) => {
        if (!disposed) setUsers(list);
      })
      .catch(() => {})
      .finally(() => {
        loading = false;
        if (!stale) return;
        stale = false;
        refresh();
      });
  };
  refresh();
  onCleanup(() => {
    disposed = true;
  });

  /** Someone who signed up after the list was loaded. */
  const isUnknown = (username: string) => Boolean(username) && !untrack(users).some((u) => u.username === username);

  const handler = (raw: unknown) => {
    const update = raw as PresenceUpdate;
    const lastSeen = new Date().toISOString();
    setUsers((prev) =>
      prev.map((u) => {
        if (u.username !== update.username) return u;
        const online = update.status === 'online';
        // Offline events carry no state except "waking"; a state change
        // replaces the work item (absent work_item clears it).
        const changed = !online || update.state !== undefined;
        return {
          ...u,
          online,
          state: changed ? update.state : u.state,
          workItem: changed ? update.workItem : u.workItem,
          // An event carrying a type only reports an admin's type change.
          ...(update.type ? { type: update.type } : { lastSeen }),
        };
      }),
    );
    // The server decides autocompleteHidden, which may depend on the type.
    if (update.type || isUnknown(update.username)) refresh();
  };
  client.on('presence', handler);
  onCleanup(() => client.off('presence', handler));

  const onUserUpdated = (raw: unknown) => {
    const { username, metadata } = raw as UserUpdated;
    const next = metadata && Object.keys(metadata).length > 0 ? metadata : undefined;
    setUsers((prev) => prev.map((u) => (u.username === username ? { ...u, metadata: next } : u)));
    if (isUnknown(username)) refresh();
  };
  client.on('user.updated', onUserUpdated);
  onCleanup(() => client.off('user.updated', onUserUpdated));

  const onProfileUpdated = (raw: unknown) => {
    const { username, avatarRef, avatarUrl, status } = raw as UserProfileUpdated;
    setUsers((prev) => prev.map((u) => (u.username === username ? { ...u, avatarRef, avatarUrl, status } : u)));
  };
  client.on('user_profile.updated', onProfileUpdated);
  onCleanup(() => client.off('user_profile.updated', onProfileUpdated));

  // autocompleteHidden may also depend on who holds a role handle. Fired for
  // claims, releases and team failover alike.
  client.on('handle.changed', refresh);
  onCleanup(() => client.off('handle.changed', refresh));

  return { users, setUsers, refresh };
}
