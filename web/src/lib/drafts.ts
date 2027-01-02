// SPDX-License-Identifier: Apache-2.0
// Unsent text, by channel (and by question, see question-note.ts). It is kept in the user's preferences, so that it
// survives a reload and follows them to another device.
import { createSignal } from 'solid-js';
import { pickedFromSpans, type CustomSend, type PickedEmoji } from './custom-media';
import { MAX_BYTES, hasHostPreferences, jsonBytes, patchPreferences, readPreferences, watchPreference } from './preferences';
import { setKeptInPage } from './rollout';

const MAX_DRAFTS = 50;

interface Draft {
  text: string;
  /** When it was last changed, in milliseconds since 1970. */
  at: number;
}

/** Drafts that the preferences have no room for. They last until the page is closed. */
const pageDrafts = new Map<string, Draft>();

function savedDrafts(): Map<string, Draft> {
  const { drafts } = readPreferences();
  if (typeof drafts !== 'object' || drafts === null) return new Map();
  return new Map(
    Object.entries(drafts as Record<string, Partial<Draft> | null>).filter(
      (e): e is [string, Draft] => typeof e[1]?.text === 'string' && e[1].text !== '' && typeof e[1].at === 'number',
    ),
  );
}

const noteKept = () => setKeptInPage('drafts', pageDrafts.size > 0 || (!hasHostPreferences() && savedDrafts().size > 0));

function keepInPage(channel: string, draft: Draft): void {
  pageDrafts.delete(channel);
  pageDrafts.set(channel, draft);
  if (pageDrafts.size > MAX_DRAFTS) pageDrafts.delete(pageDrafts.keys().next().value!);
}

export function loadDraft(channel: string): string {
  if (!channel) return '';
  const here = pageDrafts.get(channel);
  const saved = savedDrafts().get(channel);
  return (here && !(saved && saved.at > here.at) ? here : saved)?.text ?? '';
}

export function saveDraft(channel: string, body: string): void {
  if (!channel) return;
  if (!body) {
    clearDraft(channel);
    return;
  }
  const saved = savedDrafts();
  const had = saved.delete(channel);
  const draft: Draft = { text: body, at: Date.now() };
  const size = (key: string, d: Draft) => jsonBytes({ [key]: d });
  let room = MAX_BYTES.drafts - size(channel, draft);
  if (room < 0) {
    // Too long to be saved. What was saved of it is out of date.
    keepInPage(channel, draft);
    if (had) patchPreferences({ drafts: { [channel]: null } });
    noteKept();
    return;
  }
  const change: Record<string, Draft | null> = { [channel]: draft };
  let count = 1;
  for (const [key, d] of [...saved].sort(([, a], [, b]) => b.at - a.at)) {
    const bytes = size(key, d);
    if (bytes <= room && count < MAX_DRAFTS) {
      room -= bytes;
      count++;
      continue;
    }
    // The newer ones take its room.
    change[key] = null;
    keepInPage(key, d);
  }
  patchPreferences({ drafts: change });
  // The host can refuse it.
  if (savedDrafts().get(channel)?.text === body) pageDrafts.delete(channel);
  else keepInPage(channel, draft);
  noteKept();
}

export function clearDraft(channel: string): void {
  if (!channel) return;
  pageDrafts.delete(channel);
  if (savedDrafts().has(channel)) patchPreferences({ drafts: { [channel]: null } });
  noteKept();
}

const [draftsChanged, setDraftsChanged] = createSignal(0);
watchPreference('drafts', () => setDraftsChanged((n) => n + 1));

/** Counts the changes of the saved drafts, here or on another device. */
export { draftsChanged };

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

/** Forgets all drafts (tests). */
export function resetDrafts(): void {
  pageDrafts.clear();
  draftEmojis.clear();
  patchPreferences({ drafts: null });
  noteKept();
}
