// SPDX-License-Identifier: Apache-2.0
// A question card's note (its free text answer): inserting a video's time into it, and keeping the unsent text.
import { clearDraft, loadDraft, saveDraft } from './drafts';

/** `m:ss`, or `h:mm:ss` from one hour; whole seconds, rounded down. */
export function formatVideoTime(seconds: number): string {
  const total = Number.isFinite(seconds) && seconds > 0 ? Math.floor(seconds) : 0;
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const ss = String(s).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

/**
 * `insert` in `text` at the selection (replacing it), with a space before or after where the neighbouring character
 * isn't whitespace already. Returns the new text and where the caret goes (after the inserted text, without the
 * space added after it).
 */
export function insertAtSelection(
  text: string,
  start: number,
  end: number,
  insert: string,
): { text: string; caret: number } {
  const a = Math.max(0, Math.min(start, text.length));
  const b = Math.max(a, Math.min(end, text.length));
  const before = text.slice(0, a);
  const after = text.slice(b);
  const lead = before !== '' && !/\s$/.test(before) ? ' ' : '';
  const trail = after !== '' && !/^\s/.test(after) ? ' ' : '';
  const caret = before.length + lead.length + insert.length;
  return { text: before + lead + insert + trail + after, caret };
}

const KEY_PREFIX = 'question-note:';

/** The unsent note of a question message (per message, in sessionStorage as the channel drafts are). */
export const loadNote = (messageId: number | undefined): string => (messageId == null ? '' : loadDraft(KEY_PREFIX + messageId));
export const saveNote = (messageId: number | undefined, text: string): void => {
  if (messageId != null) saveDraft(KEY_PREFIX + messageId, text);
};
export const clearNote = (messageId: number | undefined): void => {
  if (messageId != null) clearDraft(KEY_PREFIX + messageId);
};
