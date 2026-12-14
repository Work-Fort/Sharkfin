// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { getApiBaseUrl } from '../client';

/**
 * Sharkfin's own view of the signed-in identity, for module-federation mode.
 *
 * Inside Scope the chat (`mount`) and the sidebar (`mountSidebar`) are separate
 * roots that can mount in either order, and the host's shared `@workfort/auth`
 * singleton is never initialised, so it cannot tell us who we are. Both roots
 * call `ensureSessionIdentity()`, which issues at most one request per API base
 * (`/forts/<fort>/api/sharkfin` in Scope, `''` when served directly) and
 * publishes the username through a module-level signal.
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

/** Forget the cached identity (sign-out, store reset, tests). */
export function resetSessionIdentity(): void {
  generation++;
  cachedBase = null;
  inflight = null;
  setSessionUsername('');
}
