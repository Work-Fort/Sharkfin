// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { getApiBaseUrl } from '../client';

/**
 * Sharkfin's own view of the signed-in identity, for module-federation mode.
 *
 * Inside Scope the chat (`mount`) and the sidebar (`mountSidebar`) are separate
 * roots that can mount in either order, and the host does not tell us who is
 * signed in. Both roots call `ensureSessionIdentity()`, which issues at most
 * one request per API base (`/forts/<fort>/api/sharkfin` in Scope, `''` when
 * served directly) and publishes the username through a module-level signal.
 */

interface SessionResponse {
  identity?: { username?: string };
}

const [sessionUsername, setSessionUsername] = createSignal('');

let cachedBase: string | null = null;
let inflight: Promise<string> | null = null;
let generation = 0;

export { sessionUsername };

export function ensureSessionIdentity(): Promise<string> {
  const base = getApiBaseUrl();
  if (inflight && cachedBase === base) return inflight;

  if (cachedBase !== base) {
    // A different fort: never show the previous fort's username.
    setSessionUsername('');
  }
  cachedBase = base;
  const gen = ++generation;

  const request = (async () => {
    try {
      const res = await fetch(`${base}/api/v1/auth/session`, { credentials: 'same-origin' });
      if (!res.ok) throw new Error(`session ${res.status}`);
      const data = (await res.json()) as SessionResponse;
      const username = data.identity?.username ?? '';
      if (gen === generation) {
        if (username) setSessionUsername(username);
        // Don't cache an empty answer: let the next caller retry.
        else inflight = null;
      }
      return username;
    } catch {
      // Let the next caller retry, but keep any username we already resolved.
      if (gen === generation) inflight = null;
      return '';
    }
  })();
  inflight = request;
  return request;
}

/** Asks the server again who is signed in; '' if it can't tell. Leaves the cached identity alone. */
export async function fetchSessionUsername(signal?: AbortSignal): Promise<string> {
  const res = await fetch(`${getApiBaseUrl()}/api/v1/auth/session`, { credentials: 'same-origin', signal });
  if (!res.ok) return '';
  return ((await res.json()) as SessionResponse).identity?.username ?? '';
}

/**
 * Why Chat could not connect: the server can't be reached, or it doesn't know who we are. A WebSocket
 * gives no reason itself.
 */
export async function connectionProblem(): Promise<'offline' | 'signed-out'> {
  try {
    const res = await fetch(`${getApiBaseUrl()}/api/v1/auth/session`, { credentials: 'same-origin' });
    if (res.status >= 500) return 'offline';
    if (!res.ok) return 'signed-out';
    return ((await res.json()) as SessionResponse).identity?.username ? 'offline' : 'signed-out';
  } catch (err) {
    // fetch rejects with a TypeError when the network fails.
    return err instanceof TypeError ? 'offline' : 'signed-out';
  }
}

/** Forget the cached identity (sign-out, store reset, tests). */
export function resetSessionIdentity(): void {
  generation++;
  cachedBase = null;
  inflight = null;
  setSessionUsername('');
}
