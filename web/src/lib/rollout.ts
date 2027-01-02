// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import type { SharkfinClient } from '@workfort/sharkfin-client';
import { deepActive } from './card-focus';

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

/**
 * Build each daemon was serving when this page load first reached it, keyed by health URL (Scope
 * can switch forts without a reload, and forts may run different builds). Module-scoped because
 * Scope keeps the federated module loaded while Chat is unmounted: a remount must compare against
 * the build this code came from, not whatever is deployed by then.
 */
const baselines = new Map<string, BuildFingerprint>();

export function resetRolloutForTests(): void {
  baselines.clear();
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

// Input types that hold typed text (a checked radio or checkbox is a pick, not unsent text).
const TEXT_INPUT_TYPES = new Set(['', 'text', 'search', 'email', 'url', 'tel', 'number', 'password']);
/** Voidable's text fields. Their text is in `value`, also before they have drawn the native field inside. */
const TEXT_HOSTS = 'void-textarea, void-input';
/** What holds the fields of a card, in a channel and on the Decisions page. */
const CARDS = '.sf-question, .sf-agent-card, void-a2ui-surface, .sf-decisions';

/** A field that takes typed text, whether or not it holds any. */
function isTextField(el: Element): boolean {
  if (el instanceof HTMLTextAreaElement || el.matches('void-textarea')) return true;
  if (el instanceof HTMLInputElement || el.matches('void-input')) {
    return TEXT_INPUT_TYPES.has((el.getAttribute('type') ?? '').toLowerCase());
  }
  if ((el as HTMLElement).isContentEditable) return true;
  const editable = el.getAttribute('contenteditable');
  return editable !== null && editable.toLowerCase() !== 'false';
}

function holdsText(el: Element): boolean {
  if (!isTextField(el)) return false;
  if (el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement || el.matches(TEXT_HOSTS)) {
    const value = (el as HTMLElement & { value?: unknown }).value ?? el.getAttribute('value') ?? '';
    return String(value).trim().length > 0;
  }
  return (el.textContent ?? '').trim().length > 0;
}

/** A field under `root` (through open shadow roots, where Voidable renders its fields) holds text. */
function hasUnsentText(root: ParentNode, depth = 0): boolean {
  if (depth > 8) return false;
  for (const el of root.querySelectorAll('*')) {
    if (holdsText(el)) return true;
    if (el.shadowRoot && hasUnsentText(el.shadowRoot, depth + 1)) return true;
  }
  return false;
}

/** An answer typed into a question card (A2UI surface) and not yet sent. */
function hasUnsentCardAnswer(doc: Document): boolean {
  const cards = doc.querySelectorAll(CARDS);
  for (const card of cards) {
    if (holdsText(card)) return true;
    if (hasUnsentText(card)) return true;
    if (card.shadowRoot && hasUnsentText(card.shadowRoot)) return true;
  }
  return false;
}

/** `el` is in a card, also from inside open shadow roots. */
function isInCard(el: Element): boolean {
  let at: Element | null = el;
  while (at) {
    if (at.closest(CARDS)) return true;
    const root = at.getRootNode();
    at = root instanceof ShadowRoot ? root.host : null;
  }
  return false;
}

/**
 * The focus is in a text field of a card, even an empty one. Chat never puts it there by itself, so a person is
 * about to type, or is dictating and the text has not arrived yet. The message composer is different: it gets the
 * focus by itself, so an idle channel would never reload if its focus counted.
 */
function isCardFieldFocused(): boolean {
  const active = deepActive();
  if (!active || !isTextField(active)) return false;
  const { readOnly, disabled } = active as HTMLInputElement;
  return !readOnly && !disabled && isInCard(active);
}

/** The field an input method (IME) is composing text in. The text may not be in the field's value yet. */
let composingIn: HTMLElement | null = null;

// For the life of the module: standalone Chat asks isUnsafeToReload() without syncMfeBusyAttribute().
if (typeof document !== 'undefined') {
  document.addEventListener('compositionstart', () => (composingIn = deepActive()), true);
  document.addEventListener('compositionend', () => (composingIn = null), true);
}

/** A field removed or left while composing may never send `compositionend`, so it must still have the focus. */
const isComposing = (): boolean => composingIn !== null && composingIn === deepActive();

let queuedFiles = 0;

/** Files attached to unsent messages, in any channel. They are kept in memory only, so a reload loses them. */
export function setQueuedFiles(count: number): void {
  queuedFiles = count;
}

const keptInPage = new Set<string>();

/** Says whether something unsent is kept in memory only, in any channel: a reload would lose it. */
export function setKeptInPage(what: 'messages' | 'drafts', kept: boolean): void {
  if (kept) keptInPage.add(what);
  else keptInPage.delete(what);
}

/**
 * Returns true while reloading the page would disrupt the user (unsent text, messages or files, text being composed,
 * an answer typed into a card or the focus in one of its text fields, playing media, an open
 * modal/drawer/lightbox, or an open Live Design pane).
 */
export function isUnsafeToReload(): boolean {
  if (queuedFiles > 0 || keptInPage.size > 0) return true;
  if (typeof document !== 'undefined') {
    const players = document.querySelectorAll<HTMLMediaElement>('void-player > :is(audio, video)');
    if ([...players].some((m) => !m.paused && !m.ended)) return true;
    if (document.querySelector('void-dialog[open], void-drawer[open], void-lightbox[open], dialog[open]')) {
      return true;
    }
    // A Live Design loses its state (camera, inputs, scroll position) on reload.
    if (document.querySelector('.sf-design-pane')) return true;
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
    if (isComposing() || isCardFieldFocused() || hasUnsentCardAnswer(document)) return true;
    const activeEl = document.activeElement as HTMLElement | null;
    if (
      activeEl &&
      (activeEl.tagName === 'TEXTAREA' || activeEl.tagName === 'VOID-COMPOSE-INPUT')
    ) {
      const val = (activeEl as HTMLTextAreaElement).value ?? '';
      if (val.trim().length > 0) return true;
    }
  }
  return false;
}

/**
 * Monitors daemon /ui/health (and WS version fallback) on WS reconnect and throttled window focus.
 * Emits `workfort:update-available` on `window` and updates `updateAvailable()` when a new build lands.
 * The baseline build outlives the monitor, so a deploy that happens while unmounted is caught on remount.
 */
export function startRolloutMonitor(
  client: Pick<SharkfinClient, 'on' | 'off'> & Partial<Pick<SharkfinClient, 'version'>>,
  opts?: { healthUrl?: string; throttleMs?: number },
): () => void {
  const healthUrl = opts?.healthUrl ?? getUIHealthUrl();
  const throttleMs = opts?.throttleMs ?? CHECK_THROTTLE_MS;

  let disposed = false;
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
      if (!current) return;
      const baseline = baselines.get(healthUrl);
      if (!baseline) {
        // Recorded even if unmounted mid-probe, so the next mount has the original build.
        baselines.set(healthUrl, current);
        return;
      }
      if (disposed || updateAvailable() !== null) return;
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

const BUSY_ATTR = 'data-wf-busy';
const BUSY_FALLBACK_MS = 1_000;

/**
 * Mirrors `isUnsafeToReload()` onto `el` as `data-wf-busy="true"` (removed when safe), so a
 * host shell such as Scope can defer auto-reload while the user has unsent text, the focus in a card's text
 * field, an open dialog/drawer/lightbox or an open Live Design pane. Re-evaluates on
 * input/composition/focus/submit events, on dialog `open` and
 * DOM mutations anywhere in the document (sidebar dialogs included), and on a slow fallback
 * timer for state the events can't see (programmatic composer clears). Returns a cleanup function that
 * removes every listener/observer/timer and the attribute.
 */
export function syncMfeBusyAttribute(
  el: HTMLElement,
  opts?: { fallbackMs?: number },
): () => void {
  let disposed = false;
  let scheduled = false;

  const apply = () => {
    scheduled = false;
    if (disposed) return;
    if (isUnsafeToReload()) {
      if (el.getAttribute(BUSY_ATTR) !== 'true') el.setAttribute(BUSY_ATTR, 'true');
    } else if (el.hasAttribute(BUSY_ATTR)) {
      el.removeAttribute(BUSY_ATTR);
    }
  };

  const schedule = () => {
    if (disposed || scheduled) return;
    scheduled = true;
    queueMicrotask(apply);
  };

  // Nothing has the focus until it arrives in the next field, so wait for that: moving between two
  // empty card fields must not look idle in between.
  const onFocusOut = () => setTimeout(schedule);

  const events = [
    'input', 'change', 'submit', 'keyup', 'focusin', 'compositionstart', 'compositionend', 'close', 'cancel',
  ];
  const doc = typeof document !== 'undefined' ? document : null;
  for (const name of events) doc?.addEventListener(name, schedule, true);
  doc?.addEventListener('focusout', onFocusOut, true);

  let observer: MutationObserver | null = null;
  if (doc && typeof MutationObserver !== 'undefined') {
    observer = new MutationObserver(schedule);
    observer.observe(doc.body ?? doc.documentElement, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['open', 'value'],
    });
  }

  const timer = setInterval(schedule, opts?.fallbackMs ?? BUSY_FALLBACK_MS);

  apply();

  return () => {
    disposed = true;
    clearInterval(timer);
    observer?.disconnect();
    for (const name of events) doc?.removeEventListener(name, schedule, true);
    doc?.removeEventListener('focusout', onFocusOut, true);
    el.removeAttribute(BUSY_ATTR);
  };
}
