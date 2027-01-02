// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach } from 'vitest';
import { formatVideoTime, insertAtSelection, loadNote, saveNote, clearNote, MAX_NOTE_BYTES, noteBytes, noteLimit, isSendKey } from '../../src/lib/question-note';
import { resetDrafts } from '../../src/lib/drafts';
import { readPreferences } from '../../src/lib/preferences';

describe('formatVideoTime', () => {
  it('formats m:ss and h:mm:ss, whole seconds rounded down', () => {
    expect(formatVideoTime(0)).toBe('0:00');
    expect(formatVideoTime(7.9)).toBe('0:07');
    expect(formatVideoTime(192)).toBe('3:12');
    expect(formatVideoTime(3725)).toBe('1:02:05');
    expect(formatVideoTime(NaN)).toBe('0:00');
  });
});

describe('insertAtSelection', () => {
  it('inserts in the middle with spaces where needed', () => {
    expect(insertAtSelection('abcd', 2, 2, '0:07')).toEqual({ text: 'ab 0:07 cd', caret: 7 });
  });
  it('adds no space next to whitespace or at an end', () => {
    expect(insertAtSelection('ab ', 3, 3, '0:07')).toEqual({ text: 'ab 0:07', caret: 7 });
    expect(insertAtSelection('', 0, 0, '0:07')).toEqual({ text: '0:07', caret: 4 });
    expect(insertAtSelection('a b', 2, 2, '0:07')).toEqual({ text: 'a 0:07 b', caret: 6 });
  });
  it('replaces a selection', () => {
    expect(insertAtSelection('cut XXX here', 4, 7, '1:00')).toEqual({ text: 'cut 1:00 here', caret: 8 });
  });
  it('appends at the end', () => {
    const t = 'too long';
    expect(insertAtSelection(t, t.length, t.length, '3:12')).toEqual({ text: 'too long 3:12', caret: 13 });
  });
});

describe('note drafts', () => {
  beforeEach(() => resetDrafts());
  it('saves, restores and clears per message', () => {
    expect(loadNote(5)).toBe('');
    saveNote(5, 'trim 0:07');
    saveNote(6, 'other');
    expect(loadNote(5)).toBe('trim 0:07');
    expect(readPreferences().drafts).toMatchObject({ 'question-note:5': { text: 'trim 0:07' } });
    clearNote(5);
    expect(loadNote(5)).toBe('');
    expect(loadNote(6)).toBe('other');
    saveNote(6, '');
    expect(loadNote(6)).toBe('');
    expect(loadNote(undefined)).toBe('');
  });
});

describe('note limit', () => {
  it('counts UTF-8 bytes of the trimmed text, as the server does', () => {
    expect(noteBytes('')).toBe(0);
    expect(noteBytes('  abc \n')).toBe(3);
    expect(noteBytes('é')).toBe(2);
    expect(noteBytes('😀')).toBe(4);
  });
  it('shows nothing until 90% of the limit', () => {
    expect(noteLimit('x'.repeat(100)).show).toBe(false);
    expect(noteLimit('x'.repeat(Math.ceil(MAX_NOTE_BYTES * 0.9) - 1)).show).toBe(false);
    const near = noteLimit('x'.repeat(Math.ceil(MAX_NOTE_BYTES * 0.9)));
    expect(near.show).toBe(true);
    expect(near.over).toBe(false);
    expect(near.left).toBe(MAX_NOTE_BYTES - Math.ceil(MAX_NOTE_BYTES * 0.9));
  });
  it('is over only past the limit', () => {
    expect(noteLimit('x'.repeat(MAX_NOTE_BYTES)).over).toBe(false);
    const over = noteLimit('x'.repeat(MAX_NOTE_BYTES + 1));
    expect(over.over).toBe(true);
    expect(over.left).toBe(-1);
    expect(noteLimit('é'.repeat(MAX_NOTE_BYTES / 2 + 1)).over).toBe(true);
  });
});

describe('isSendKey', () => {
  const key = (init: KeyboardEventInit) => isSendKey(new KeyboardEvent('keydown', { key: 'Enter', ...init }));
  it('Enter sends; Shift+Enter and an IME\'s Enter do not', () => {
    expect(key({})).toBe(true);
    expect(key({ shiftKey: true })).toBe(false);
    expect(key({ isComposing: true })).toBe(false);
    expect(key({ key: 'a' })).toBe(false);
  });
});
