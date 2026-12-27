// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { pickedFromSpans, type CustomSend, type PickedEmoji } from './custom-media';

const DRAFTS_STORAGE_KEY = 'sharkfin:drafts';
const MAX_DRAFTS = 50;

const memoryDrafts = new Map<string, string>();
let hydrated = false;

function readStorage(): void {
  if (hydrated || typeof sessionStorage === 'undefined') {
    hydrated = true;
    return;
  }
  hydrated = true;
  try {
    const raw = sessionStorage.getItem(DRAFTS_STORAGE_KEY);
    if (!raw) return;
    const parsed = JSON.parse(raw) as unknown;
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return;
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === 'string' && v.length > 0) {
        memoryDrafts.set(k, v);
      }
    }
  } catch {
    // Ignore storage access or malformed JSON errors.
  }
}

function writeStorage(): void {
  if (typeof sessionStorage === 'undefined') return;
  try {
    if (memoryDrafts.size === 0) {
      sessionStorage.removeItem(DRAFTS_STORAGE_KEY);
      return;
    }
    const entries = Array.from(memoryDrafts.entries()).slice(-MAX_DRAFTS);
    sessionStorage.setItem(DRAFTS_STORAGE_KEY, JSON.stringify(Object.fromEntries(entries)));
  } catch {
    // Ignore storage quota / security errors.
  }
}

export function loadDraft(channel: string): string {
  if (!channel) return '';
  readStorage();
  return memoryDrafts.get(channel) ?? '';
}

export function saveDraft(channel: string, body: string): void {
  if (!channel) return;
  readStorage();
  if (!body) {
    memoryDrafts.delete(channel);
  } else {
    memoryDrafts.delete(channel);
    memoryDrafts.set(channel, body);
    while (memoryDrafts.size > MAX_DRAFTS) {
      const oldestKey = memoryDrafts.keys().next().value;
      if (oldestKey === undefined) break;
      memoryDrafts.delete(oldestKey);
    }
  }
  writeStorage();
}

export function clearDraft(channel: string): void {
  if (!channel) return;
  readStorage();
  if (memoryDrafts.delete(channel)) {
    writeStorage();
  }
}

/** The picked emojis of a draft, with the text they belong to: they mean nothing in any other. Kept for this page only. */
const draftEmojis = new Map<string, { body: string; picked: PickedEmoji[] }>();

export function saveDraftEmojis(channel: string, body: string, picked: PickedEmoji[]): void {
  if (picked.length > 0) draftEmojis.set(channel, { body, picked });
  else draftEmojis.delete(channel);
}

export function loadDraftEmojis(channel: string, body: string): PickedEmoji[] {
  const saved = draftEmojis.get(channel);
  return saved?.body === body ? saved.picked : [];
}

const [restoredDraft, setRestoredDraft] = createSignal<{ channel: string } | null>(null);

/** The channel whose draft was last put back by restoreDraft, so an open composer can show it. */
export { restoredDraft };

/** Puts unsent text back in a channel's draft, ahead of anything typed since. */
export function restoreDraft(channel: string, body: string, spans?: CustomSend['customEmojiSpans']): void {
  if (!channel || !body) return;
  const typed = loadDraft(channel);
  const text = typed ? `${body}\n${typed}` : body;
  const later = loadDraftEmojis(channel, typed).map((p) => ({
    ...p,
    start: p.start + body.length + 1,
    end: p.end + body.length + 1,
  }));
  saveDraft(channel, text);
  saveDraftEmojis(channel, text, [...pickedFromSpans(body, spans), ...later]);
  setRestoredDraft({ channel });
}

export function resetDrafts(): void {
  memoryDrafts.clear();
  draftEmojis.clear();
  hydrated = false;
  if (typeof sessionStorage !== 'undefined') {
    try {
      sessionStorage.removeItem(DRAFTS_STORAGE_KEY);
    } catch {
      // Ignore storage access failures.
    }
  }
}
