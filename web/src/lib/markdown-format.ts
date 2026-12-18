// SPDX-License-Identifier: Apache-2.0
/**
 * Markdown formatting for the composer's toolbar and shortcuts. Each format is one contiguous
 * replacement (so the composer can apply it through replaceRange() and keep it on the undo stack)
 * plus the selection to leave afterwards. The wire format stays plain Markdown.
 */

export type FormatKind = 'bold' | 'italic' | 'strike' | 'code' | 'link' | 'list';

/** A draft and its selection. */
export interface TextState {
  value: string;
  start: number;
  end: number;
}

/** Replace value[start, end) with text, then select [selectionStart, selectionEnd) of the result. */
export interface FormatEdit {
  start: number;
  end: number;
  text: string;
  selectionStart: number;
  selectionEnd: number;
}

/** The draft and selection an edit leaves. */
export function applyEdit(state: TextState, edit: FormatEdit): TextState {
  return {
    value: `${state.value.slice(0, edit.start)}${edit.text}${state.value.slice(edit.end)}`,
    start: edit.selectionStart,
    end: edit.selectionEnd,
  };
}

/** Whether `marker` ends right before `pos` (a lone `*` is italic only when not part of `**`, unless `***`). */
function markerBefore(value: string, pos: number, marker: string): boolean {
  if (pos < marker.length || value.slice(pos - marker.length, pos) !== marker) return false;
  if (marker === '*') return value[pos - 2] !== '*' || value.slice(pos - 3, pos) === '***';
  return true;
}

function markerAfter(value: string, pos: number, marker: string): boolean {
  if (value.slice(pos, pos + marker.length) !== marker) return false;
  if (marker === '*') return value[pos + 1] !== '*' || value.slice(pos, pos + 3) === '***';
  return true;
}

/** Whether text is wrapped in marker on both sides (with the same `*` versus `**` care). */
function wrappedIn(text: string, marker: string): boolean {
  if (text.length < marker.length * 2) return false;
  return markerAfter(text, 0, marker) && markerBefore(text, text.length, marker);
}

function toggleInline(state: TextState, marker: string): FormatEdit {
  const { value, start, end } = state;
  const selected = value.slice(start, end);
  const m = marker.length;
  if (selected && wrappedIn(selected, marker)) {
    const inner = selected.slice(m, selected.length - m);
    return { start, end, text: inner, selectionStart: start, selectionEnd: start + inner.length };
  }
  if (markerBefore(value, start, marker) && markerAfter(value, end, marker)) {
    return { start: start - m, end: end + m, text: selected, selectionStart: start - m, selectionEnd: end - m };
  }
  return {
    start,
    end,
    text: `${marker}${selected}${marker}`,
    selectionStart: start + m,
    selectionEnd: end + m,
  };
}

const FENCE_OPEN = '```\n';
const FENCE_CLOSE = '\n```';

function toggleFence(state: TextState): FormatEdit {
  const { value, start, end } = state;
  const selected = value.slice(start, end);
  if (selected.startsWith(FENCE_OPEN) && selected.endsWith(FENCE_CLOSE) && selected.length >= 8) {
    const inner = selected.slice(FENCE_OPEN.length, selected.length - FENCE_CLOSE.length);
    return { start, end, text: inner, selectionStart: start, selectionEnd: start + inner.length };
  }
  if (
    value.slice(start - FENCE_OPEN.length, start) === FENCE_OPEN &&
    value.slice(end, end + FENCE_CLOSE.length) === FENCE_CLOSE
  ) {
    const from = start - FENCE_OPEN.length;
    return { start: from, end: end + FENCE_CLOSE.length, text: selected, selectionStart: from, selectionEnd: from + selected.length };
  }
  const lead = start > 0 && value[start - 1] !== '\n' ? '\n' : '';
  const trail = end < value.length && value[end] !== '\n' ? '\n' : '';
  const open = `${lead}${FENCE_OPEN}`;
  return {
    start,
    end,
    text: `${open}${selected}${FENCE_CLOSE}${trail}`,
    selectionStart: start + open.length,
    selectionEnd: start + open.length + selected.length,
  };
}

const URL_RE = /^https?:\/\/\S+$/i;

function insertLink(state: TextState): FormatEdit {
  const { value, start, end } = state;
  const selected = value.slice(start, end);
  if (URL_RE.test(selected)) {
    return { start, end, text: `[](${selected})`, selectionStart: start + 1, selectionEnd: start + 1 };
  }
  if (selected) {
    const urlAt = start + selected.length + 3;
    return { start, end, text: `[${selected}](url)`, selectionStart: urlAt, selectionEnd: urlAt + 3 };
  }
  return { start, end, text: '[text](url)', selectionStart: start + 1, selectionEnd: start + 5 };
}

const BULLET = '- ';

function toggleList(state: TextState): FormatEdit {
  const { value, start, end } = state;
  // A selection that ends at the very start of a line does not take that line in.
  const lastPos = end > start && value[end - 1] === '\n' ? end - 1 : end;
  const lineStart = value.lastIndexOf('\n', start - 1) + 1;
  const nextBreak = value.indexOf('\n', lastPos);
  const lineEnd = nextBreak < 0 ? value.length : nextBreak;
  const lines = value.slice(lineStart, lineEnd).split('\n');
  const counted = lines.length === 1 ? lines : lines.filter((l) => l.trim() !== '');
  const allListed = counted.length > 0 && counted.every((l) => l.startsWith(BULLET));
  const next = lines.map((l) => {
    if (allListed) return l.startsWith(BULLET) ? l.slice(BULLET.length) : l;
    if (lines.length > 1 && l.trim() === '') return l;
    return l.startsWith(BULLET) ? l : `${BULLET}${l}`;
  });
  const text = next.join('\n');
  if (start === end) {
    const shift = allListed ? -BULLET.length : lines[0].startsWith(BULLET) ? 0 : BULLET.length;
    const caret = Math.max(lineStart, start + shift);
    return { start: lineStart, end: lineEnd, text, selectionStart: caret, selectionEnd: caret };
  }
  return { start: lineStart, end: lineEnd, text, selectionStart: lineStart, selectionEnd: lineStart + text.length };
}

/** The edit that applies (or removes) one format at the selection. */
export function formatMarkdown(kind: FormatKind, state: TextState): FormatEdit {
  const len = state.value.length;
  const start = Math.max(0, Math.min(state.start, len));
  const end = Math.max(start, Math.min(state.end, len));
  const s = { value: state.value, start, end };
  switch (kind) {
    case 'bold':
      return toggleInline(s, '**');
    case 'italic':
      return toggleInline(s, '*');
    case 'strike':
      return toggleInline(s, '~~');
    case 'code':
      return s.value.slice(start, end).includes('\n') ? toggleFence(s) : toggleInline(s, '`');
    case 'link':
      return insertLink(s);
    case 'list':
      return toggleList(s);
  }
}

/**
 * The format a composer key press asks for: Ctrl/Cmd+B bold, Ctrl/Cmd+I italic, Ctrl/Cmd+Shift+X
 * strikethrough, Ctrl/Cmd+Shift+U link. Ctrl/Cmd+K stays the quick switcher's.
 */
export function formatShortcut(
  e: Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'shiftKey' | 'altKey' | 'isComposing'>,
): FormatKind | null {
  if (e.isComposing || e.altKey || !(e.ctrlKey || e.metaKey)) return null;
  const key = e.key.toLowerCase();
  if (!e.shiftKey) {
    if (key === 'b') return 'bold';
    if (key === 'i') return 'italic';
    return null;
  }
  if (key === 'x') return 'strike';
  if (key === 'u') return 'link';
  return null;
}
