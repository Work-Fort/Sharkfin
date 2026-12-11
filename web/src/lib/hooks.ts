// SPDX-License-Identifier: Apache-2.0
import { createSignal, getOwner, onCleanup } from 'solid-js';
import { getAuthClient, type User } from '@workfort/auth';

/** Tracks the signed-in user exposed by the host shell's shared @workfort/auth singleton. */
export function useAuth() {
  const client = getAuthClient();
  const [user, setUser] = createSignal<User | null>(client.getUser());
  const isAuthenticated = () => user() !== null;

  const onChange = (u: User | null) => setUser(u);
  const onLogout = () => setUser(null);
  client.on('change', onChange);
  client.on('logout', onLogout);
  onCleanup(() => {
    client.off('change', onChange);
    client.off('logout', onLogout);
  });

  return { user, isAuthenticated };
}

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

export interface IdleDetectionOptions {
  onActive: () => void;
  onIdle: () => void;
  timeoutMs?: number;
}

const DEFAULT_IDLE_TIMEOUT_MS = 5 * 60 * 1000;

/** Tracks user activity and reports transitions between active and idle states. */
export function useIdleDetection(opts: IdleDetectionOptions) {
  const timeoutMs = opts.timeoutMs ?? DEFAULT_IDLE_TIMEOUT_MS;
  let idle = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const resetTimer = () => {
    if (timer !== undefined) clearTimeout(timer);
    if (idle) {
      idle = false;
      opts.onActive();
    }
    timer = setTimeout(() => {
      idle = true;
      opts.onIdle();
    }, timeoutMs);
  };

  const onVisibility = () => {
    if (document.hidden) {
      if (timer !== undefined) clearTimeout(timer);
      if (!idle) {
        idle = true;
        opts.onIdle();
      }
    } else {
      resetTimer();
    }
  };

  const events = ['mousemove', 'keydown', 'mousedown', 'touchstart'] as const;
  if (typeof window !== 'undefined' && typeof document !== 'undefined') {
    for (const ev of events) {
      window.addEventListener(ev, resetTimer, { passive: true });
    }
    document.addEventListener('visibilitychange', onVisibility);
    resetTimer();
  }

  const dispose = () => {
    if (timer !== undefined) clearTimeout(timer);
    if (typeof window !== 'undefined' && typeof document !== 'undefined') {
      for (const ev of events) {
        window.removeEventListener(ev, resetTimer);
      }
      document.removeEventListener('visibilitychange', onVisibility);
    }
  };

  if (getOwner()) {
    onCleanup(dispose);
  }
  return { dispose };
}
