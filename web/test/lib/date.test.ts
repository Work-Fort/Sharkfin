// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach, vi } from 'vitest';
import { createMemo, createRoot } from 'solid-js';
import {
  formatDateLabel,
  formatFileTimestamp,
  formatFullTimestamp,
  formatLocalizedTimestamp,
  formatTime,
  formatTimestampForSpeech,
  formatTimestampTooltip,
  isSameDay,
  statsTimeZone,
} from '../../src/lib/date';
import { getEffectiveTimeZone, getEffectiveTimeZoneOffsets } from '@workfort/ui/time';
import { syncHostTime } from '../helpers';

// Build local ISO-like timestamps for fixed local wall-clock hours so tests stay timezone-independent.
function localISO(hour: number, minute: number, second = 0): string {
  const d = new Date(2026, 11, 11, hour, minute, second, 0);
  return d.toISOString();
}

// Node builds with small-icu fall back en-GB to base en (h12); only assert en-GB 24h when ICU supports it.
const hasFullIcuEnGB24h =
  new Intl.DateTimeFormat('en-GB', { timeStyle: 'short' }).resolvedOptions().hourCycle === 'h23';
const h24Locales = hasFullIcuEnGB24h
  ? ['en-GB', 'en-CA-u-hc-h23', 'en-US-u-hc-h23']
  : ['en-CA-u-hc-h23', 'en-US-u-hc-h23'];

describe('formatTime', () => {
  afterEach(() => {
    delete (window as any).WorkFortAndroid;
    delete (window as any).__WORKFORT_HOUR_CYCLE__;
    delete document.documentElement.dataset.hourCycle;
    syncHostTime();
  });

  it('omits leading zero and dots in 12-hour AM/PM locales', () => {
    const afternoon = formatTime(localISO(14, 51), 'en-US');
    expect(afternoon).toBe('2:51 PM');

    const afternoonCA = formatTime(localISO(14, 51), 'en-CA');
    expect(afternoonCA).toBe('2:51 PM');

    const morning = formatTime(localISO(9, 5), 'en-US');
    expect(morning).toBe('9:05 AM');

    const morningCA = formatTime(localISO(9, 5), 'en-CA');
    expect(morningCA).toBe('9:05 AM');
  });

  it('uses zero-padded 24-hour format without AM/PM when locale or hourCycle is 24h', () => {
    for (const loc of h24Locales) {
      expect(formatTime(localISO(14, 51), loc)).toBe('14:51');
      expect(formatTime(localISO(9, 5), loc)).toBe('09:05');
    }
    expect(formatTime(localISO(14, 51), 'en-US-u-hc-h23')).toBe('14:51');
    expect(formatTime(localISO(9, 5), 'en-US-u-hc-h23')).toBe('09:05');
  });

  it('honors Scope Android 24h bridge and workfort:hour-cycle event', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    syncHostTime();
    expect(formatTime(localISO(14, 51), 'en-CA')).toBe('14:51');
    expect(formatTime(localISO(9, 5), 'en-CA')).toBe('09:05');

    delete (window as any).WorkFortAndroid;
    window.dispatchEvent(new CustomEvent('workfort:hour-cycle', { detail: { hourCycle: 'h12', is24Hour: false } }));
    expect(formatTime(localISO(14, 51), 'en-CA')).toBe('2:51 PM');

    window.dispatchEvent(new CustomEvent('workfort:hour-cycle', { detail: { hourCycle: 'h23', is24Hour: true } }));
    expect(formatTime(localISO(14, 51), 'en-CA')).toBe('14:51');
  });

  it('returns empty string for invalid timestamps', () => {
    expect(formatTime('not-a-date')).toBe('');
  });
});

describe('formatFullTimestamp', () => {
  afterEach(() => {
    delete (window as any).WorkFortAndroid;
    delete (window as any).__WORKFORT_HOUR_CYCLE__;
    delete document.documentElement.dataset.hourCycle;
    syncHostTime();
  });

  it('includes date, seconds, and normalized AM/PM without dots in 12h locales', () => {
    const afternoon = formatFullTimestamp(localISO(14, 51, 7), 'en-US');
    expect(afternoon).toContain('2026');
    expect(afternoon).toContain('2:51:07 PM');

    const afternoonCA = formatFullTimestamp(localISO(14, 51, 7), 'en-CA');
    expect(afternoonCA).toContain('2026');
    expect(afternoonCA).toContain('2:51:07 PM');
  });

  it('uses zero-padded 24-hour format with seconds when locale or hourCycle is 24h', () => {
    for (const loc of h24Locales) {
      const morning = formatFullTimestamp(localISO(9, 5, 7), loc);
      const afternoon = formatFullTimestamp(localISO(14, 51, 7), loc);
      expect(morning).toContain('09:05:07');
      expect(afternoon).toContain('14:51:07');
      expect(morning).not.toMatch(/\b[AP]M\b/);
    }
    expect(formatFullTimestamp(localISO(9, 5, 7), 'en-US-u-hc-h23')).toContain('09:05:07');
    expect(formatFullTimestamp(localISO(14, 51, 7), 'en-US-u-hc-h23')).toContain('14:51:07');
  });

  it('honors WorkFortAndroid and workfort:hour-cycle events', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    syncHostTime();
    expect(formatFullTimestamp(localISO(14, 51, 7), 'en-CA')).toContain('14:51:07');

    delete (window as any).WorkFortAndroid;
    window.dispatchEvent(new CustomEvent('workfort:hour-cycle', { detail: { hourCycle: 'h12', is24Hour: false } }));
    expect(formatFullTimestamp(localISO(14, 51, 7), 'en-CA')).toContain('2:51:07 PM');
  });

  it('returns empty string for invalid timestamps', () => {
    expect(formatFullTimestamp('not-a-date')).toBe('');
  });
});

describe('message timestamp formatting', () => {
  const now = new Date(2026, 11, 13, 12, 0);
  const local = (y: number, mo: number, d: number) => new Date(y, mo, d, 15, 46).toISOString();

  it('shows only the time on the same local day', () => {
    expect(formatLocalizedTimestamp(local(2026, 11, 13), 'en-US-u-hc-h12', now)).toBe('3:46 PM');
    expect(formatLocalizedTimestamp(local(2026, 11, 13), 'en-US-u-hc-h23', now)).toBe('15:46');
  });

  it('adds the date on another day, and the year in another year', () => {
    const sameYear = formatLocalizedTimestamp(local(2026, 11, 12), 'en-US-u-hc-h12', now);
    expect(sameYear).toMatch(/^Dec 12,? (at )?3:46 PM$/);
    expect(formatLocalizedTimestamp(local(2025, 11, 13), 'en-US-u-hc-h12', now)).toMatch(
      /^Dec 13, 2025,? (at )?3:46 PM$/,
    );
  });

  it('gives the tooltip the full time, zone and original string', () => {
    const tip = formatTimestampTooltip('2026-12-13T21:46Z', 'en-US-u-hc-h23');
    expect(tip).toContain('Dec 1');
    expect(tip).toContain('2026');
    expect(tip).toMatch(/:\d{2}:00 (GMT|UTC|[A-Z]{2,5})/);
    expect(tip.endsWith('(2026-12-13T21:46Z)')).toBe(true);
  });

  it('spells out the month for speech', () => {
    expect(formatTimestampForSpeech(local(2026, 11, 12), 'en-US-u-hc-h12', now)).toMatch(
      /^December 12,? (at )?3:46 PM$/,
    );
  });

  it('returns nothing for an invalid timestamp', () => {
    expect(formatLocalizedTimestamp('2026-02-31T10:00Z')).toBe('');
    expect(formatTimestampTooltip('nope')).toBe('');
    expect(formatTimestampForSpeech('2026-12-13')).toBe('');
  });
});

describe('host time-zone override', () => {
  const clear = () => {
    delete (window as any).__WORKFORT_TIME_ZONE__;
    delete document.documentElement.dataset.timeZone;
  };
  const defaultShort = (iso: string) =>
    new Intl.DateTimeFormat('en-US', { timeStyle: 'short', hourCycle: 'h23' }).format(new Date(iso));

  afterEach(() => {
    clear();
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: {} }));
    syncHostTime();
  });

  it('reads the global first, then the <html data-time-zone> attribute', () => {
    syncHostTime();
    expect(getEffectiveTimeZone()).toBeUndefined();
    document.documentElement.dataset.timeZone = '+05:30';
    syncHostTime();
    expect(getEffectiveTimeZone()).toBe('+05:30');
    (window as any).__WORKFORT_TIME_ZONE__ = 'Etc/GMT+6';
    syncHostTime();
    expect(getEffectiveTimeZone()).toBe('Etc/GMT+6');
  });

  it('formats in an inverted-sign Etc/GMT zone set by the global', () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'Etc/GMT+6';
    syncHostTime();
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US-u-hc-h23')).toBe('21:30');
    expect(formatFullTimestamp('2026-12-14T03:30:07Z', 'en-US-u-hc-h23')).toMatch(/Dec 13, 2026,? 21:30:07/);
    expect(formatTimestampTooltip('2026-12-14T03:30Z', 'en-US-u-hc-h23')).toMatch(/Dec 13, 2026,? 21:30:00 GMT-6 \(2026-12-14T03:30Z\)$/);
  });

  it('formats in a non-whole-hour offset set by the attribute', () => {
    document.documentElement.dataset.timeZone = '+05:30';
    syncHostTime();
    expect(formatTime('2026-12-13T19:00:00Z', 'en-US-u-hc-h23')).toBe('00:30');
  });

  it('follows workfort:time-zone events and reverts to the default on {}', () => {
    const iso = '2026-12-14T03:30:00Z';
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
    expect(formatTime(iso, 'en-US-u-hc-h23')).toBe('09:00');
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
    expect(formatTime(iso, 'en-US-u-hc-h23')).toBe('21:30');
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: {} }));
    expect(formatTime(iso, 'en-US-u-hc-h23')).toBe(defaultShort(iso));
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '' } }));
    expect(formatTime(iso, 'en-US-u-hc-h23')).toBe(defaultShort(iso));
  });

  it('falls back to the attribute when the event carries no zone', () => {
    document.documentElement.dataset.timeZone = 'Etc/GMT+6';
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: {} }));
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US-u-hc-h23')).toBe('21:30');
  });

  it('ignores an invalid zone instead of throwing', () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'Not/AZone';
    syncHostTime();
    syncHostTime();
    expect(getEffectiveTimeZone()).toBeUndefined();
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US-u-hc-h23')).toBe(defaultShort('2026-12-14T03:30:00Z'));
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+99:99' } }));
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US-u-hc-h23')).toBe(defaultShort('2026-12-14T03:30:00Z'));
    expect(() => formatDateLabel('2026-12-14T03:30:00Z')).not.toThrow();
  });

  it('decides calendar days in the host zone', () => {
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
    expect(isSameDay('2026-12-13T19:00:00Z', '2026-12-13T17:00:00Z')).toBe(true);
    expect(isSameDay('2026-12-14T05:59:00Z', '2026-12-14T06:00:00Z')).toBe(false);
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
    expect(isSameDay('2026-12-13T19:00:00Z', '2026-12-13T17:00:00Z')).toBe(false);
    expect(isSameDay('2026-12-13T18:29:00Z', '2026-12-13T00:00:00Z')).toBe(true);
  });

  it('labels Today, Yesterday and other dates across midnight and the year', () => {
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
    const now = new Date('2026-12-14T05:00:00Z'); // Dec 13, 23:00 in UTC-6
    expect(formatDateLabel('2026-12-13T07:00:00Z', 'en-US', now)).toBe('Today');
    expect(formatDateLabel('2026-12-13T05:00:00Z', 'en-US', now)).toBe('Yesterday');
    expect(formatDateLabel('2026-12-12T05:00:00Z', 'en-US', now)).toBe('December 11');

    const newYear = new Date('2027-01-01T07:00:00Z'); // Jan 1 2027, 01:00 in UTC-6
    expect(formatDateLabel('2027-01-01T06:30:00Z', 'en-US', newYear)).toBe('Today');
    expect(formatDateLabel('2027-01-01T05:00:00Z', 'en-US', newYear)).toBe('Yesterday');
    expect(formatDateLabel('2026-12-30T07:00:00Z', 'en-US', newYear)).toBe('December 30, 2026');
  });

  it('uses host-zone days for inline timestamps and speech', () => {
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
    const now = new Date('2026-12-13T19:00:00Z'); // Dec 14, 00:30 in +05:30
    expect(formatLocalizedTimestamp('2026-12-13T19:15Z', 'en-US-u-hc-h23', now)).toBe('00:45');
    expect(formatLocalizedTimestamp('2026-12-13T18:00Z', 'en-US-u-hc-h12', now)).toMatch(/^Dec 13,? (at )?11:30 PM$/);
    expect(formatTimestampForSpeech('2026-12-13T18:00Z', 'en-US-u-hc-h12', now)).toMatch(
      /^December 13,? (at )?11:30 PM$/,
    );
    const newYear = new Date('2026-12-31T19:00:00Z'); // Jan 1 2027, 00:30 in +05:30
    expect(formatLocalizedTimestamp('2026-12-31T18:00Z', 'en-US-u-hc-h23', newYear)).toMatch(
      /^Dec 31, 2026,? (at )?23:30$/,
    );
  });

  it('updates reactive computations when the zone changes', () => {
    const { label, dispose } = createRoot((dispose) => ({
      label: createMemo(() => formatTime('2026-12-14T03:30:00Z', 'en-US-u-hc-h23')),
      dispose,
    }));
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
    expect(label()).toBe('21:30');
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
    expect(label()).toBe('09:00');
    dispose();
  });
});

describe('host time-zone offsets over time', () => {
  // America/Edmonton: UTC-7 until the 2026-03-08 change, then UTC-6.
  const CHANGE = Date.parse('2026-03-08T09:00:00Z');
  const EDMONTON = [
    { fromUtcMs: Date.parse('2025-11-02T08:00:00Z'), offsetMinutes: -420 },
    { fromUtcMs: CHANGE, offsetMinutes: -360 },
  ];
  const send = (detail: unknown) => window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail }));
  const setGlobals = (offsets: unknown, timeZone = 'Etc/GMT+6') => {
    (window as any).__WORKFORT_TIME_ZONE__ = timeZone;
    (window as any).__WORKFORT_TIME_ZONE_OFFSETS__ = offsets;
  };
  const clearGlobals = () => {
    delete (window as any).__WORKFORT_TIME_ZONE__;
    delete (window as any).__WORKFORT_TIME_ZONE_OFFSETS__;
  };
  const time = (iso: string) => formatTime(iso, 'en-US-u-hc-h23');

  afterEach(() => {
    vi.restoreAllMocks();
    clearGlobals();
    syncHostTime();
  });

  it('reads the list when the module loads', async () => {
    setGlobals(EDMONTON);
    vi.resetModules();
    const fresh = await import('../../src/lib/date');
    expect(fresh.formatTime('2026-01-15T18:00:00Z', 'en-US-u-hc-h23')).toBe('11:00');
    expect(fresh.formatTime('2026-07-15T18:00:00Z', 'en-US-u-hc-h23')).toBe('12:00');
  });

  it('uses the offset of each date in every format', () => {
    setGlobals(EDMONTON);
    syncHostTime();
    const now = new Date('2026-12-15T18:00:00Z');
    expect(time('2026-01-15T18:00:00Z')).toBe('11:00');
    expect(time('2026-07-15T18:00:00Z')).toBe('12:00');
    expect(formatFullTimestamp('2026-01-15T18:00:07Z', 'en-US-u-hc-h23')).toMatch(/Jan 15, 2026,? 11:00:07/);
    expect(formatTimestampTooltip('2026-01-15T18:00Z', 'en-US-u-hc-h23')).toMatch(/11:00:00 GMT-7 \(/);
    expect(formatTimestampTooltip('2026-07-15T18:00Z', 'en-US-u-hc-h23')).toMatch(/12:00:00 GMT-6 \(/);
    expect(formatLocalizedTimestamp('2026-01-15T18:00Z', 'en-US-u-hc-h23', now)).toMatch(/^Jan 15,? (at )?11:00$/);
    expect(formatTimestampForSpeech('2026-01-15T18:00Z', 'en-US-u-hc-h23', now)).toMatch(/^January 15,? (at )?11:00$/);
  });

  it('puts a message near midnight under the day of its own offset', () => {
    setGlobals(EDMONTON);
    syncHostTime();
    // 23:30 on Jan 14 at UTC-7, but 00:30 on Jan 15 at today's UTC-6.
    const late = '2026-01-15T06:30:00Z';
    expect(formatDateLabel(late, 'en-US', new Date('2026-07-15T18:00:00Z'))).toBe('January 14');
    expect(isSameDay(late, '2026-01-14T18:00:00Z')).toBe(true);
    expect(isSameDay(late, '2026-01-15T18:00:00Z')).toBe(false);
    // "now" is after the change and the message before it: 23:30 on Mar 7, seen on Mar 8.
    const now = new Date('2026-03-08T18:00:00Z');
    expect(formatDateLabel('2026-03-08T06:30:00Z', 'en-US', now)).toBe('Yesterday');
    expect(formatLocalizedTimestamp('2026-03-08T06:30Z', 'en-US-u-hc-h23', now)).toMatch(/^Mar 7,? (at )?23:30$/);
  });

  it('switches at the exact transition instant', () => {
    setGlobals(EDMONTON);
    syncHostTime();
    expect(time(new Date(CHANGE - 1).toISOString())).toBe('01:59');
    expect(time(new Date(CHANGE).toISOString())).toBe('03:00');
  });

  it('extends the first and last entries to all earlier and later times', () => {
    setGlobals(EDMONTON);
    syncHostTime();
    expect(time('2001-07-15T18:00:00Z')).toBe('11:00');
    expect(time('2040-01-15T18:00:00Z')).toBe('12:00');
  });

  it('handles half-hour offsets', () => {
    setGlobals(
      [
        { fromUtcMs: 0, offsetMinutes: 570 },
        { fromUtcMs: CHANGE, offsetMinutes: -210 },
      ],
      '-03:30',
    );
    syncHostTime();
    expect(time('2026-01-15T18:00:00Z')).toBe('03:30');
    expect(time('2026-07-15T18:00:00Z')).toBe('14:30');
    expect(formatTimestampTooltip('2026-07-15T18:00Z', 'en-US-u-hc-h23')).toMatch(/14:30:00 GMT-3:30 \(/);
  });

  it('handles offsets that are not whole minutes', () => {
    setGlobals([{ fromUtcMs: 0, offsetMinutes: -453.5 }]);
    syncHostTime();
    expect(formatFullTimestamp('2026-01-15T18:00:00Z', 'en-US-u-hc-h23')).toMatch(/10:26:30$/);
  });

  it('works on engines without offset time zones', async () => {
    const Real = Intl.DateTimeFormat;
    vi.spyOn(Intl, 'DateTimeFormat').mockImplementation(function (locale: any, opts: any) {
      if (/^[+-]/.test(opts?.timeZone ?? '')) throw new RangeError('Invalid time zone specified');
      return new Real(locale, opts);
    } as any);
    setGlobals([
      { fromUtcMs: 0, offsetMinutes: -420 },
      { fromUtcMs: CHANGE, offsetMinutes: 330 },
    ]);
    vi.resetModules();
    const fresh = await import('../../src/lib/date');
    expect(fresh.formatTimestampTooltip('2026-01-15T06:30Z', 'en-US-u-hc-h23')).toMatch(
      /Jan 14, 2026,? (at )?23:30:00 UTC-7 \(/,
    );
    expect(fresh.formatTimestampTooltip('2026-07-15T19:00Z', 'en-US-u-hc-h23')).toMatch(
      /Jul 16, 2026,? (at )?00:30:00 UTC\+5:30 \(/,
    );
    expect(fresh.isSameDay('2026-01-15T06:30:00Z', '2026-01-14T18:00:00Z')).toBe(true);
  });

  it.each([
    ['not an array', { fromUtcMs: 0, offsetMinutes: -420 }],
    ['an empty list', []],
    ['a null entry', [EDMONTON[0], null]],
    ['a missing field', [EDMONTON[0], { fromUtcMs: CHANGE }]],
    ['a numeric string', [{ fromUtcMs: 0, offsetMinutes: '-420' }]],
    ['a NaN offset', [{ fromUtcMs: 0, offsetMinutes: NaN }]],
    ['an infinite start', [{ fromUtcMs: -Infinity, offsetMinutes: -420 }]],
    ['an unsorted list', [EDMONTON[1], EDMONTON[0]]],
    ['an offset below -1080', [EDMONTON[0], { fromUtcMs: CHANGE, offsetMinutes: -1081 }]],
    ['an offset above 1080', [EDMONTON[0], { fromUtcMs: CHANGE, offsetMinutes: 1081 }]],
  ])('ignores the whole list and uses the single value for %s', (_, offsets) => {
    setGlobals(offsets);
    syncHostTime();
    expect(getEffectiveTimeZoneOffsets()).toBeUndefined();
    expect(time('2026-01-15T18:00:00Z')).toBe('12:00');

    setGlobals(EDMONTON);
    send({ timeZone: 'Etc/GMT+6', offsets });
    expect(time('2026-01-15T18:00:00Z')).toBe('12:00');
  });

  it('accepts offsets at the limits', () => {
    setGlobals([
      { fromUtcMs: 0, offsetMinutes: -1080 },
      { fromUtcMs: CHANGE, offsetMinutes: 1080 },
    ]);
    syncHostTime();
    expect(time('2026-01-15T18:00:00Z')).toBe('00:00');
    expect(time('2026-07-15T18:00:00Z')).toBe('12:00');
  });

  it('updates live when only the list changes, then clears', () => {
    const iso = '2026-01-15T18:00:00Z';
    const { label, dispose } = createRoot((dispose) => ({ label: createMemo(() => time(iso)), dispose }));
    const before = label();
    send({ timeZone: 'Etc/GMT+6' });
    expect(label()).toBe('12:00');
    send({ timeZone: 'Etc/GMT+6', offsets: EDMONTON });
    expect(label()).toBe('11:00');
    send({ timeZone: 'Etc/GMT+6', offsets: [{ fromUtcMs: 0, offsetMinutes: -480 }] });
    expect(label()).toBe('10:00');
    send({});
    expect(label()).toBe(before);
    dispose();
  });

  it('re-reads the global list when the event carries none', () => {
    setGlobals(EDMONTON);
    send({ timeZone: 'Etc/GMT+6' });
    expect(time('2026-01-15T18:00:00Z')).toBe('11:00');
    clearGlobals();
    send({ timeZone: 'Etc/GMT+6' }); // An older Scope sends only the single value.
    expect(time('2026-01-15T18:00:00Z')).toBe('12:00');
  });
});

describe('hour format precedence', () => {
  const shown = () => {
    syncHostTime();
    return formatTime(localISO(14, 5), 'en-US');
  };
  afterEach(() => {
    delete (window as any).WorkFortAndroid;
    delete (window as any).__WORKFORT_HOUR_CYCLE__;
    delete document.documentElement.dataset.hourCycle;
    syncHostTime();
  });

  it('takes the global, then <html data-hour-cycle>, then WorkFortAndroid, then the language', () => {
    expect(shown()).toBe('2:05 PM');
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    expect(shown()).toBe('14:05');
    document.documentElement.dataset.hourCycle = 'h12';
    expect(shown()).toBe('2:05 PM');
    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h23';
    expect(shown()).toBe('14:05');
  });
});

describe('statsTimeZone', () => {
  const browser = new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  afterEach(() => {
    delete (window as any).__WORKFORT_TIME_ZONE__;
    delete (window as any).__WORKFORT_TIME_ZONE_OFFSETS__;
    syncHostTime();
  });
  it.each([
    ['America/Edmonton', undefined, 'America/Edmonton'],
    ['Etc/GMT+6', [{ fromUtcMs: 0, offsetMinutes: -360 }], 'Etc/GMT+6'],
    ['+09:00', undefined, 'Etc/GMT-9'],
    ['+00:00', undefined, 'UTC'],
    ['+05:30', undefined, browser],
    [undefined, undefined, browser],
  ])('names the zone for %s with offsets %j', (zone, offsets, name) => {
    (window as any).__WORKFORT_TIME_ZONE__ = zone;
    (window as any).__WORKFORT_TIME_ZONE_OFFSETS__ = offsets;
    syncHostTime();
    expect(statsTimeZone()).toBe(name);
  });
});

describe('formatFileTimestamp', () => {
  it('uses the host time zone and is safe in file names', () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'Etc/GMT+6';
    syncHostTime();
    try {
      expect(formatFileTimestamp(new Date('2026-12-15T06:03:02Z'))).toBe('2026-12-15-000302');
    } finally {
      delete (window as any).__WORKFORT_TIME_ZONE__;
      syncHostTime();
    }
  });
});
