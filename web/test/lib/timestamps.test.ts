// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { parseTimestamp, splitTimestamps } from '../../src/lib/timestamps';

const found = (text: string, opts?: { markdown?: boolean }) =>
  splitTimestamps(text, opts)
    .filter((s) => s.type === 'timestamp')
    .map((s) => s.value);

describe('splitTimestamps', () => {
  it.each([
    '2026-12-13T21:46Z',
    '2026-12-13 21:46Z',
    '2026-12-13T21:46:09Z',
    '2026-12-13T21:46:09.123456789Z',
    '2026-12-13T16:46:00-05:00',
    '2026-12-14T03:16+0530',
  ])('matches %s', (iso) => {
    expect(found(`at ${iso}.`)).toEqual([iso]);
  });

  it('keeps the surrounding text', () => {
    expect(splitTimestamps('from (2026-12-13T21:00Z), to 2026-12-13T22:00Z!')).toEqual([
      { type: 'text', value: 'from (' },
      { type: 'timestamp', value: '2026-12-13T21:00Z' },
      { type: 'text', value: '), to ' },
      { type: 'timestamp', value: '2026-12-13T22:00Z' },
      { type: 'text', value: '!' },
    ]);
  });

  it.each([
    '2026-12-13',
    '2026-12-13T21:46',
    '21:46Z',
    '2026-02-31T10:00Z',
    '2026-02-29T10:00Z',
    '2026-13-01T10:00Z',
    '2026-12-13T25:00Z',
    '2026-12-13T21:60Z',
    '2026-12-13T21:46+24:00',
    'https://x.test/a?t=2026-12-13T21:46Z',
    'https://x.test/a,2026-12-13T21:46Z',
    'logs/2026-12-13T21:46Z',
    'backup-2026-12-13T21:46Z',
    '2026-12-13T21:46Z.log',
    '2026-12-13T21:46Z-rc1',
    '12026-12-13T21:46Z',
  ])('leaves %s untouched', (text) => {
    expect(found(text)).toEqual([]);
  });

  it('accepts a leap day', () => {
    expect(found('2028-02-29T10:00Z')).toHaveLength(1);
  });

  it('treats emphasis markers as boundaries only for markdown source', () => {
    expect(found('**2026-12-13T21:46Z**')).toEqual([]);
    expect(found('**2026-12-13T21:46Z**', { markdown: true })).toEqual(['2026-12-13T21:46Z']);
  });
});

describe('parseTimestamp', () => {
  it('applies the offset', () => {
    expect(parseTimestamp('2026-12-13T16:46-0500')?.toISOString()).toBe('2026-12-13T21:46:00.000Z');
  });

  it('rejects anything but a whole timestamp', () => {
    expect(parseTimestamp('at 2026-12-13T21:46Z')).toBeNull();
  });
});
