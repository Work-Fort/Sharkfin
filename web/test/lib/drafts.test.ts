// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach } from 'vitest';
import { loadDraft, saveDraft, clearDraft, resetDrafts, restoreDraft } from '../../src/lib/drafts';

describe('drafts store helper', () => {
  beforeEach(() => {
    resetDrafts();
  });

  it('saves, loads, and clears per-channel drafts', () => {
    expect(loadDraft('general')).toBe('');
    saveDraft('general', 'draft one');
    saveDraft('sharkfin', 'draft two');
    expect(loadDraft('general')).toBe('draft one');
    expect(loadDraft('sharkfin')).toBe('draft two');

    clearDraft('general');
    expect(loadDraft('general')).toBe('');
    expect(loadDraft('sharkfin')).toBe('draft two');
  });

  it('deletes entry when saved empty string', () => {
    saveDraft('general', 'hello');
    expect(loadDraft('general')).toBe('hello');
    saveDraft('general', '');
    expect(loadDraft('general')).toBe('');
  });

  it('puts unsent text back ahead of anything typed since', () => {
    restoreDraft('general', 'unsent');
    expect(loadDraft('general')).toBe('unsent');
    saveDraft('general', 'typed since');
    restoreDraft('general', 'unsent');
    expect(loadDraft('general')).toBe('unsent\ntyped since');
  });
});
