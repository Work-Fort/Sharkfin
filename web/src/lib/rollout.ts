// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import type { SharkfinClient } from '@workfort/sharkfin-client';
import { getWorkFortVoice } from './voice';

/** Derive the /ui/health URL for checking build version and UI hash. */
export function getUIHealthUrl(): string {
  if (typeof location === 'undefined') return '/ui/health';
  const match = location.pathname.match(/^\/forts\/([^/]+)/);
  if (match) {
    return `/forts/${match[1]}/api/sharkfin/ui/health`;
  }
  return '/ui/health';
}

export interface BuildFingerprint {
  version?: string;
  uiHash?: string;
}

export interface RolloutUpdateDetail {
  service: 'sharkfin';
  version?: string;
  ui_hash?: string;
}

const CHECK_THROTTLE_MS = 60_000;

const [updateAvailable, setUpdateAvailable] = createSignal<RolloutUpdateDetail | null>(null);

export { updateAvailable };

export function resetRolloutForTests(): void {
  setUpdateAvailable(null);
}

/** Fetches the daemon's current UI version & asset hash bypassing caches. */
export async function fetchBuildFingerprint(url = getUIHealthUrl()): Promise<BuildFingerprint | null> {
  if (typeof fetch !== 'function') return null;
  try {
    const res = await fetch(url, { cache: 'no-store', credentials: 'same-origin' });
    if (!res.ok) return null;
    const data = (await res.json()) as { version?: unknown; ui_hash?: unknown };
    const version = typeof data.version === 'string' ? data.version.trim() : undefined;
    const uiHash = typeof data.ui_hash === 'string' ? data.ui_hash.trim() : undefined;
    if (!version && !uiHash) return null;
    return {
      ...(version ? { version } : {}),
      ...(uiHash ? { uiHash } : {}),
    };
  } catch {
    return null;
  }
}

export function hasFingerprintChanged(
  initial: BuildFingerprint | null,
  next: BuildFingerprint | null,
): boolean {
  if (!initial || !next) return false;
  if (initial.uiHash && next.uiHash && initial.uiHash !== next.uiHash) {
    return true;
  }
  if (initial.version && next.version && initial.version !== next.version) {
    return true;
  }
  return false;
}

/**
 * Returns true while reloading the page would disrupt the user (unsaved non-empty composer text,
 * open modal/drawer, or active voice dictation).
 */
export function isUnsafeToReload(): boolean {
  if (typeof document !== 'undefined') {
    if (document.querySelector('void-dialog[open], void-drawer[open], dialog[open]')) {
      return true;
    }
    const compose = document.querySelector('void-compose-input') as
      | (HTMLElement & { value?: string; shadowRoot?: ShadowRoot | null })
      | null;
    if (compose) {
      const composeVal =
        compose.value ??
        compose.getAttribute('value') ??
        compose.shadowRoot?.querySelector('textarea')?.value ??
        compose.querySelector('textarea')?.value ??
        '';
      if (composeVal.trim().length > 0) {
        return true;
      }
    }
    const activeEl = document.activeElement as HTMLElement | null;
    if (
      activeEl &&
      (activeEl.tagName === 'TEXTAREA' || activeEl.tagName === 'VOID-COMPOSE-INPUT')
    ) {
      const val = (activeEl as HTMLTextAreaElement).value ?? '';
      if (val.trim().length > 0) return true;
    }
  }

  const voiceState = getWorkFortVoice()?.getStatus()?.state;
  if (voiceState && voiceState !== 'idle') {
    return true;
  }
  return false;
}

/**
 * Monitors daemon /ui/health (and WS version fallback) on WS reconnect and throttled window focus.
 * Emits `workfort:update-available` on `window` and updates `updateAvailable()` when a new build lands.
 */
export function startRolloutMonitor(
  client: Pick<SharkfinClient, 'on' | 'off'> & Partial<Pick<SharkfinClient, 'version'>>,
  opts?: { healthUrl?: string; throttleMs?: number },
): () => void {
  const healthUrl = opts?.healthUrl ?? getUIHealthUrl();
  const throttleMs = opts?.throttleMs ?? CHECK_THROTTLE_MS;

  let disposed = false;
  let baseline: BuildFingerprint | null = null;
  let checking = false;
  let lastCheckedAt = 0;

  async function probe(force: boolean) {
    if (disposed || checking || updateAvailable() !== null) return;
    const now = Date.now();
    if (!force && now - lastCheckedAt < throttleMs) return;
    checking = true;
    lastCheckedAt = now;
    try {
      let current = await fetchBuildFingerprint(healthUrl);
      if (!current && typeof client.version === 'function') {
        try {
          const ver = (await client.version()).trim();
          if (ver) current = { version: ver };
        } catch {
          // Ignore transient version RPC errors.
        }
      }
      if (disposed || !current) return;
      if (!baseline) {
        baseline = current;
        return;
      }
      if (hasFingerprintChanged(baseline, current)) {
        const detail: RolloutUpdateDetail = {
          service: 'sharkfin',
          ...(current.version ? { version: current.version } : {}),
          ...(current.uiHash ? { ui_hash: current.uiHash } : {}),
        };
        setUpdateAvailable(detail);
        if (typeof window !== 'undefined') {
          window.dispatchEvent(new CustomEvent('workfort:update-available', { detail }));
        }
      }
    } finally {
      checking = false;
    }
  }

  void probe(true);

  const onReconnect = () => {
    void probe(true);
  };
  const onResume = () => {
    if (typeof document !== 'undefined' && document.hidden) return;
    void probe(false);
  };

  client.on?.('reconnect', onReconnect);
  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', onResume);
  }
  if (typeof window !== 'undefined') {
    window.addEventListener('focus', onResume);
  }

  return () => {
    disposed = true;
    client.off?.('reconnect', onReconnect);
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', onResume);
    }
    if (typeof window !== 'undefined') {
      window.removeEventListener('focus', onResume);
    }
  };
}
