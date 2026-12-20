// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  DEFAULT_ENTITY_PREFIXES,
  entityTone,
  isSafeEntityRoute,
  matchEntityCode,
  splitEntities,
} from '../../src/lib/entities';

const ids = (text: string, prefixes?: readonly string[]) =>
  splitEntities(text, prefixes).filter((s) => s.type === 'entity').map((s) => (s as { id: string }).id);

describe('splitEntities', () => {
  it('finds 8- and 12-hex work items and 16-hex docs', () => {
    expect(ids('see wi_04063536 and wi_0123456789ab, doc_5022e24a7566f03c')).toEqual([
      'wi_04063536',
      'wi_0123456789ab',
      'doc_5022e24a7566f03c',
    ]);
  });

  it('keeps the text around an ID intact', () => {
    expect(splitEntities('Fixed wi_04063536.')).toEqual([
      { type: 'text', value: 'Fixed ' },
      { type: 'entity', id: 'wi_04063536' },
      { type: 'text', value: '.' },
    ]);
  });

  it('leaves trailing punctuation outside the ID', () => {
    for (const p of ['.', ',', ')', ':', ';', '?', '!']) {
      expect(ids(`(wi_04063536${p}`)).toEqual(['wi_04063536']);
    }
  });

  it('matches after delimiters only', () => {
    for (const before of [' ', '(', '[', '{', '"', "'", ',', ':', ';', '\n']) {
      expect(ids(`x${before}wi_04063536`)).toEqual(['wi_04063536']);
    }
    for (const before of ['/', '.', '-', '_', '@', '#', 'a', '1']) {
      expect(ids(`x${before}wi_04063536`)).toEqual([]);
    }
  });

  it('rejects IDs glued to identifier characters or with the wrong length', () => {
    expect(ids('wi_04063536x wi_0406353 wi_0123456789abc doc_5022e24a7566f03')).toEqual([]);
    expect(ids('wi_04063536/foo wi_04063536-bar wi_04063536_baz wi_04063536.md')).toEqual([]);
    expect(ids('WI_04063536 wi_ABCDEF12')).toEqual([]);
  });

  it('honors the prefix allowlist, adding stp_ and trn_ only when listed', () => {
    expect(ids('stp_df_review and trn_df_start')).toEqual([]);
    expect(ids('stp_df_review and trn_df_start, wi_04063536', ['stp_', 'trn_', 'wi_'])).toEqual([
      'stp_df_review',
      'trn_df_start',
      'wi_04063536',
    ]);
    expect(ids('wi_04063536 doc_5022e24a7566f03c', ['doc_'])).toEqual(['doc_5022e24a7566f03c']);
    expect(ids('wi_04063536', [])).toEqual([]);
  });

  it('finds 8- to 12-hex Flow instances when ins_ is listed', () => {
    const prefixes = ['wi_', 'doc_', 'ins_'];
    expect(splitEntities('Board ins_f7d25fe5.', prefixes)).toEqual([
      { type: 'text', value: 'Board ' },
      { type: 'entity', id: 'ins_f7d25fe5' },
      { type: 'text', value: '.' },
    ]);
    expect(ids('wi_04063536 in (ins_0123456789ab)', prefixes)).toEqual(['wi_04063536', 'ins_0123456789ab']);
    expect(ids('ins_xyz foo_ins_f7d25fe5 ins_f7d25fe ins_0123456789abc ins_f7d25fe5_x /ins_f7d25fe5', prefixes)).toEqual([]);
    expect(ids('ins_f7d25fe5')).toEqual([]);
  });

  it('finds IDs of any valid advertised prefix', () => {
    const text = 'prj_d7eeca12 ms_1234abcd tm_ab5a3679aa23f47e ins_f7d25fe5 custom_0123456789ab';
    expect(ids(text)).toEqual([]);
    expect(ids(text, ['prj_', 'ms_', 'tm_', 'ins_', 'custom_'])).toEqual(text.split(' '));
    expect(ids(text, ['custom_'])).toEqual(['custom_0123456789ab']);
    expect(ids('my_view2_1234abcd', ['my_view2_'])).toEqual(['my_view2_1234abcd']);
  });

  it('matches only 8 to 16 hex digits after a prefix it has no pattern for', () => {
    expect(
      ids('custom_1234abc custom_0123456789abcdef0 custom_settings custom_1234ABCD xcustom_1234abcd', ['custom_']),
    ).toEqual([]);
  });

  it('ignores malformed prefixes and keeps the valid ones', () => {
    const bad = ['foo', 'a+b_', '', '_', '_a_', '1a_', 'Foo_', '.*_', '(_', 'a|b_', 'wi_\n', `${'a'.repeat(17)}_`];
    const text = `foo1234abcd a+b_1234abcd aab_1234abcd 1a_1234abcd Foo_1234abcd b_1234abcd ${'a'.repeat(17)}_1234abcd 1234abcd`;
    expect(ids(text, bad)).toEqual([]);
    for (const p of bad) expect(ids(text, [p])).toEqual([]);
    expect(ids(`${text} wi_04063536`, [...bad, 'wi_'])).toEqual(['wi_04063536']);
    expect(ids('wi_04063536', [null, 7, 'wi_'] as unknown as string[])).toEqual(['wi_04063536']);
  });

  it('defaults to wi_ and doc_', () => {
    expect(DEFAULT_ENTITY_PREFIXES).toEqual(['wi_', 'doc_']);
  });
});

describe('matchEntityCode', () => {
  it('matches a single exact ID, surrounding spaces aside', () => {
    expect(matchEntityCode('wi_04063536')).toBe('wi_04063536');
    expect(matchEntityCode(' doc_5022e24a7566f03c ')).toBe('doc_5022e24a7566f03c');
  });

  it('rejects multi-token code and partial IDs', () => {
    expect(matchEntityCode('flow items get wi_04063536')).toBeNull();
    expect(matchEntityCode('wi_04063536.')).toBeNull();
    expect(matchEntityCode('stp_df_review')).toBeNull();
    expect(matchEntityCode('stp_df_review', ['stp_'])).toBe('stp_df_review');
    expect(matchEntityCode('custom_0123456789ab')).toBeNull();
    expect(matchEntityCode('custom_0123456789ab', ['custom_'])).toBe('custom_0123456789ab');
  });

  it('matches a Flow instance ID when ins_ is listed', () => {
    expect(matchEntityCode('ins_f7d25fe5', ['ins_'])).toBe('ins_f7d25fe5');
    expect(matchEntityCode('ins_xyz', ['ins_'])).toBeNull();
    expect(matchEntityCode('foo_ins_f7d25fe5', ['ins_'])).toBeNull();
    expect(matchEntityCode('ins_f7d25fe5')).toBeNull();
  });
});

describe('isSafeEntityRoute', () => {
  it('allows same-origin paths and http(s) URLs', () => {
    expect(isSafeEntityRoute('/forts/kaz/flow/work-items/wi_04063536?project_id=p')).toBe(true);
    expect(isSafeEntityRoute('https://example.test/x')).toBe(true);
  });

  it('rejects script, protocol-relative and malformed routes', () => {
    expect(isSafeEntityRoute('javascript:alert(1)')).toBe(false);
    expect(isSafeEntityRoute('//evil.test/x')).toBe(false);
    expect(isSafeEntityRoute('data:text/html,x')).toBe(false);
    expect(isSafeEntityRoute('/a b')).toBe(false);
    expect(isSafeEntityRoute('')).toBe(false);
    expect(isSafeEntityRoute(undefined)).toBe(false);
  });
});

describe('entityTone', () => {
  it('keeps known tones and falls back to neutral', () => {
    expect(entityTone('success')).toBe('success');
    expect(entityTone('danger')).toBe('danger');
    expect(entityTone('purple')).toBe('neutral');
    expect(entityTone(undefined)).toBe('neutral');
  });
});
