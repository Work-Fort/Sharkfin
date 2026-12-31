// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';

/** Signal-backed permission set for gating UI affordances from Sharkfin capabilities. */
export function usePermissions(initial: string[] = []) {
  const [permsSet, setPermsSet] = createSignal<Set<string>>(new Set(initial));

  function can(permission: string): boolean {
    return permsSet().has(permission);
  }

  function update(perms: string[]): void {
    setPermsSet(new Set(perms));
  }

  const permissions = () => [...permsSet()];

  return { can, update, permissions };
}
