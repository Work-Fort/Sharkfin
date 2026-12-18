// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { applyEdit, formatMarkdown, formatShortcut, type FormatKind } from '../../src/lib/markdown-format';

/**
 * Writes a state as text with `[` `]` marking the selection (or `|` for a caret), applies the
 * format and returns the result in the same notation.
 */
function run(kind: FormatKind, marked: string): string {
  const caret = marked.indexOf('|');
  let value: string;
  let start: number;
  let end: number;
  if (caret >= 0) {
    value = marked.replace('|', '');
    start = end = caret;
  } else {
    start = marked.indexOf('[[');
    end = marked.indexOf(']]') - 2;
    value = marked.replace('[[', '').replace(']]', '');
  }
  const next = applyEdit({ value, start, end }, formatMarkdown(kind, { value, start, end }));
  if (next.start === next.end) return `${next.value.slice(0, next.start)}|${next.value.slice(next.start)}`;
  return `${next.value.slice(0, next.start)}[[${next.value.slice(next.start, next.end)}]]${next.value.slice(next.end)}`;
}

describe('formatMarkdown: inline styles', () => {
  it('wraps a selection in bold, italic and strikethrough markers, keeping the inner text selected', () => {
    expect(run('bold', 'say [[hello]] now')).toBe('say **[[hello]]** now');
    expect(run('italic', 'say [[hello]] now')).toBe('say *[[hello]]* now');
    expect(run('strike', 'say [[hello]] now')).toBe('say ~~[[hello]]~~ now');
  });

  it('unwraps when the markers surround the selection', () => {
    expect(run('bold', 'say **[[hello]]** now')).toBe('say [[hello]] now');
    expect(run('italic', 'say *[[hello]]* now')).toBe('say [[hello]] now');
    expect(run('strike', 'say ~~[[hello]]~~ now')).toBe('say [[hello]] now');
  });

  it('unwraps when the selection includes the markers', () => {
    expect(run('bold', 'say [[**hello**]] now')).toBe('say [[hello]] now');
    expect(run('strike', 'say [[~~hello~~]] now')).toBe('say [[hello]] now');
  });

  it('does not take bold markers for italic ones', () => {
    expect(run('italic', 'say **[[hello]]** now')).toBe('say ***[[hello]]*** now');
    expect(run('italic', 'say [[**hello**]] now')).toBe('say *[[**hello**]]* now');
    expect(run('italic', 'say ***[[hello]]*** now')).toBe('say **[[hello]]** now');
  });

  it('inserts an empty pair with the caret inside on an empty selection', () => {
    expect(run('bold', 'a |b')).toBe('a **|**b');
    expect(run('italic', '|')).toBe('*|*');
    expect(run('strike', 'x|')).toBe('x~~|~~');
  });

  it('strips an empty pair when the caret sits between the markers', () => {
    expect(run('bold', 'a **|**b')).toBe('a |b');
    expect(run('italic', '*|*')).toBe('|');
    expect(run('strike', 'x~~|~~')).toBe('x|');
  });
});

describe('formatMarkdown: code', () => {
  it('wraps a one-line selection in backticks and toggles it off', () => {
    expect(run('code', 'run [[ls -la]] here')).toBe('run `[[ls -la]]` here');
    expect(run('code', 'run `[[ls -la]]` here')).toBe('run [[ls -la]] here');
    expect(run('code', 'run [[`ls -la`]] here')).toBe('run [[ls -la]] here');
  });

  it('inserts a pair of backticks with the caret inside on an empty selection', () => {
    expect(run('code', 'a |')).toBe('a `|`');
    expect(run('code', 'a `|`')).toBe('a |');
  });

  it('wraps a multi-line selection in a fenced block and toggles it off', () => {
    expect(run('code', '[[a\nb]]')).toBe('```\n[[a\nb]]\n```');
    expect(run('code', '```\n[[a\nb]]\n```')).toBe('[[a\nb]]');
    expect(run('code', '[[```\na\nb\n```]]')).toBe('[[a\nb]]');
  });

  it('puts a fenced block on lines of its own', () => {
    expect(run('code', 'see [[a\nb]] ok')).toBe('see \n```\n[[a\nb]]\n```\n ok');
  });
});

describe('formatMarkdown: link', () => {
  it('turns a selected URL into a link with the caret in the label', () => {
    expect(run('link', 'go [[https://example.com/x]] now')).toBe('go [|](https://example.com/x) now');
    expect(run('link', '[[http://a.b]]')).toBe('[|](http://a.b)');
  });

  it('turns selected text into a link label with "url" selected', () => {
    expect(run('link', 'see [[the docs]] now')).toBe('see [the docs]([[url]]) now');
  });

  it('inserts a link template with "text" selected on an empty selection', () => {
    expect(run('link', 'see |')).toBe('see [[[text]]](url)');
  });
});

describe('formatMarkdown: bulleted list', () => {
  it('prefixes the line at the caret and keeps the caret on its text', () => {
    expect(run('list', 'one\ntw|o\nthree')).toBe('one\n- tw|o\nthree');
  });

  it('toggles the prefix off the line at the caret', () => {
    expect(run('list', 'one\n- tw|o\nthree')).toBe('one\ntw|o\nthree');
  });

  it('prefixes every selected line and selects the list', () => {
    expect(run('list', 'x\no[[ne\ntw]]o\ny')).toBe('x\n[[- one\n- two]]\ny');
  });

  it('removes the prefix when every selected line has it', () => {
    expect(run('list', '[[- one\n- two]]')).toBe('[[one\ntwo]]');
  });

  it('adds the prefix to the lines missing it when only some have it', () => {
    expect(run('list', '[[- one\ntwo]]')).toBe('[[- one\n- two]]');
  });

  it('skips blank lines in a multi-line selection', () => {
    expect(run('list', '[[one\n\ntwo]]')).toBe('[[- one\n\n- two]]');
  });

  it('does not take in the next line when the selection ends at its start', () => {
    expect(run('list', '[[one\n]]two')).toBe('[[- one]]\ntwo');
  });

  it('lists an empty draft', () => {
    expect(run('list', '|')).toBe('- |');
  });
});

describe('applyEdit', () => {
  it('replaces the edit range and reports the new selection', () => {
    expect(
      applyEdit({ value: 'abc', start: 1, end: 2 }, { start: 1, end: 2, text: 'XY', selectionStart: 3, selectionEnd: 3 }),
    ).toEqual({ value: 'aXYc', start: 3, end: 3 });
  });
});

describe('formatShortcut', () => {
  const key = (k: string, mods: Partial<KeyboardEvent> = {}) =>
    ({ key: k, ctrlKey: false, metaKey: false, shiftKey: false, altKey: false, isComposing: false, ...mods }) as KeyboardEvent;

  it('maps Ctrl/Cmd+B, Ctrl/Cmd+I, Ctrl/Cmd+Shift+X and Ctrl/Cmd+Shift+U', () => {
    expect(formatShortcut(key('b', { ctrlKey: true }))).toBe('bold');
    expect(formatShortcut(key('b', { metaKey: true }))).toBe('bold');
    expect(formatShortcut(key('i', { ctrlKey: true }))).toBe('italic');
    expect(formatShortcut(key('X', { ctrlKey: true, shiftKey: true }))).toBe('strike');
    expect(formatShortcut(key('U', { metaKey: true, shiftKey: true }))).toBe('link');
  });

  it('leaves Ctrl/Cmd+K (the quick switcher) and other keys alone', () => {
    expect(formatShortcut(key('k', { ctrlKey: true }))).toBeNull();
    expect(formatShortcut(key('k', { metaKey: true }))).toBeNull();
    expect(formatShortcut(key('b'))).toBeNull();
    expect(formatShortcut(key('x', { ctrlKey: true }))).toBeNull();
    expect(formatShortcut(key('u', { ctrlKey: true }))).toBeNull();
  });

  it('ignores Shift+B/I, Alt combinations and IME composition', () => {
    expect(formatShortcut(key('B', { ctrlKey: true, shiftKey: true }))).toBeNull();
    expect(formatShortcut(key('I', { ctrlKey: true, shiftKey: true }))).toBeNull();
    expect(formatShortcut(key('b', { ctrlKey: true, altKey: true }))).toBeNull();
    expect(formatShortcut(key('b', { ctrlKey: true, isComposing: true }))).toBeNull();
  });
});
