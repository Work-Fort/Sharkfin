// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { SharkfinClient, User, PresenceUpdate, UserUpdated } from '@workfort/sharkfin-client';

export function createUserStore(client: SharkfinClient) {
  const [users, setUsers] = createSignal<User[]>([]);

  const refresh = () => {
    client.users().then(setUsers).catch(() => {});
  };
  refresh();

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
    if (update.type) refresh();
  };
  client.on('presence', handler);
  onCleanup(() => client.off('presence', handler));

  const onUserUpdated = (raw: unknown) => {
    const { username, metadata } = raw as UserUpdated;
    const next = metadata && Object.keys(metadata).length > 0 ? metadata : undefined;
    setUsers((prev) => prev.map((u) => (u.username === username ? { ...u, metadata: next } : u)));
  };
  client.on('user.updated', onUserUpdated);
  onCleanup(() => client.off('user.updated', onUserUpdated));

  // autocompleteHidden may also depend on who holds a role handle. Fired for
  // claims, releases and team failover alike.
  client.on('handle.changed', refresh);
  onCleanup(() => client.off('handle.changed', refresh));

  return { users, setUsers };
}
