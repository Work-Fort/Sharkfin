// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import { createMemo, createRoot } from 'solid-js';
import {
  formatDateLabel,
  formatFullTimestamp,
  formatLocalizedTimestamp,
  formatTime,
  formatTimestampForSpeech,
  formatTimestampTooltip,
  isSameDay,
  readHostHourCycle,
  readHostTimeZone,
  syncHostHourCycle,
  syncHostTimeZone,
} from '../../src/lib/date';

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
    syncHostHourCycle();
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
    expect(formatTime(localISO(14, 51), 'en-US', 'h23')).toBe('14:51');
    expect(formatTime(localISO(9, 5), 'en-US', 'h23')).toBe('09:05');
  });

  it('honors Scope Android 24h bridge and workfort:hour-cycle event', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    syncHostHourCycle();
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
    syncHostHourCycle();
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
    expect(formatFullTimestamp(localISO(9, 5, 7), 'en-US', 'h23')).toContain('09:05:07');
    expect(formatFullTimestamp(localISO(14, 51, 7), 'en-US', 'h23')).toContain('14:51:07');
  });

  it('honors WorkFortAndroid and workfort:hour-cycle events', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    syncHostHourCycle();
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
    expect(formatLocalizedTimestamp(local(2026, 11, 13), 'en-US', 'h12', now)).toBe('3:46 PM');
    expect(formatLocalizedTimestamp(local(2026, 11, 13), 'en-US', 'h23', now)).toBe('15:46');
  });

  it('adds the date on another day, and the year in another year', () => {
    const sameYear = formatLocalizedTimestamp(local(2026, 11, 12), 'en-US', 'h12', now);
    expect(sameYear).toMatch(/^Dec 12,? (at )?3:46 PM$/);
    expect(formatLocalizedTimestamp(local(2025, 11, 13), 'en-US', 'h12', now)).toMatch(
      /^Dec 13, 2025,? (at )?3:46 PM$/,
    );
  });

  it('gives the tooltip the full time, zone and original string', () => {
    const tip = formatTimestampTooltip('2026-12-13T21:46Z', 'en-US', 'h23');
    expect(tip).toContain('Dec 1');
    expect(tip).toContain('2026');
    expect(tip).toMatch(/:\d{2}:00 (GMT|UTC|[A-Z]{2,5})/);
    expect(tip.endsWith('(2026-12-13T21:46Z)')).toBe(true);
  });

  it('spells out the month for speech', () => {
    expect(formatTimestampForSpeech(local(2026, 11, 12), 'en-US', 'h12', now)).toMatch(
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
    syncHostTimeZone();
  });

  it('reads the global first, then the <html data-time-zone> attribute', () => {
    expect(readHostTimeZone()).toBeUndefined();
    document.documentElement.dataset.timeZone = '+05:30';
    expect(readHostTimeZone()).toBe('+05:30');
    (window as any).__WORKFORT_TIME_ZONE__ = 'Etc/GMT+6';
    expect(readHostTimeZone()).toBe('Etc/GMT+6');
  });

  it('formats in an inverted-sign Etc/GMT zone set by the global', () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'Etc/GMT+6';
    syncHostTimeZone();
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US', 'h23')).toBe('21:30');
    expect(formatFullTimestamp('2026-12-14T03:30:07Z', 'en-US', 'h23')).toMatch(/Dec 13, 2026,? 21:30:07/);
    expect(formatTimestampTooltip('2026-12-14T03:30Z', 'en-US', 'h23')).toMatch(/Dec 13, 2026,? 21:30:00 GMT-6 \(2026-12-14T03:30Z\)$/);
  });

  it('formats in a non-whole-hour offset set by the attribute', () => {
    document.documentElement.dataset.timeZone = '+05:30';
    syncHostTimeZone();
    expect(formatTime('2026-12-13T19:00:00Z', 'en-US', 'h23')).toBe('00:30');
  });

  it('follows workfort:time-zone events and reverts to the default on {}', () => {
    const iso = '2026-12-14T03:30:00Z';
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
    expect(formatTime(iso, 'en-US', 'h23')).toBe('09:00');
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
    expect(formatTime(iso, 'en-US', 'h23')).toBe('21:30');
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: {} }));
    expect(formatTime(iso, 'en-US', 'h23')).toBe(defaultShort(iso));
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '' } }));
    expect(formatTime(iso, 'en-US', 'h23')).toBe(defaultShort(iso));
  });

  it('falls back to the attribute when the event carries no zone', () => {
    document.documentElement.dataset.timeZone = 'Etc/GMT+6';
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: {} }));
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US', 'h23')).toBe('21:30');
  });

  it('ignores an invalid zone instead of throwing', () => {
    (window as any).__WORKFORT_TIME_ZONE__ = 'Not/AZone';
    syncHostTimeZone();
    expect(readHostTimeZone()).toBeUndefined();
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US', 'h23')).toBe(defaultShort('2026-12-14T03:30:00Z'));
    window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+99:99' } }));
    expect(formatTime('2026-12-14T03:30:00Z', 'en-US', 'h23')).toBe(defaultShort('2026-12-14T03:30:00Z'));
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
    expect(formatLocalizedTimestamp('2026-12-13T19:15Z', 'en-US', 'h23', now)).toBe('00:45');
    expect(formatLocalizedTimestamp('2026-12-13T18:00Z', 'en-US', 'h12', now)).toMatch(/^Dec 13,? (at )?11:30 PM$/);
    expect(formatTimestampForSpeech('2026-12-13T18:00Z', 'en-US', 'h12', now)).toMatch(
      /^December 13,? (at )?11:30 PM$/,
    );
    const newYear = new Date('2026-12-31T19:00:00Z'); // Jan 1 2027, 00:30 in +05:30
    expect(formatLocalizedTimestamp('2026-12-31T18:00Z', 'en-US', 'h23', newYear)).toMatch(
      /^Dec 31, 2026,? (at )?23:30$/,
    );
  });

  it('updates reactive computations when the zone changes', () => {
    createRoot((dispose) => {
      const label = createMemo(() => formatTime('2026-12-14T03:30:00Z', 'en-US', 'h23'));
      window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: 'Etc/GMT+6' } }));
      expect(label()).toBe('21:30');
      window.dispatchEvent(new CustomEvent('workfort:time-zone', { detail: { timeZone: '+05:30' } }));
      expect(label()).toBe('09:00');
      dispose();
    });
  });
});

describe('readHostHourCycle precedence', () => {
  afterEach(() => {
    delete (window as any).WorkFortAndroid;
    delete (window as any).__WORKFORT_HOUR_CYCLE__;
    delete document.documentElement.dataset.hourCycle;
    syncHostHourCycle();
  });

  it('__WORKFORT_HOUR_CYCLE__ overrides a disagreeing WorkFortAndroid', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h12';
    expect(readHostHourCycle()).toBe('h12');
    (window as any).WorkFortAndroid = { is24HourFormat: () => false };
    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h23';
    expect(readHostHourCycle()).toBe('h23');
  });

  it('<html data-hour-cycle> overrides a disagreeing WorkFortAndroid', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    document.documentElement.dataset.hourCycle = 'h12';
    expect(readHostHourCycle()).toBe('h12');
    syncHostHourCycle();
    expect(formatTime(localISO(14, 5), 'en-CA')).toMatch(/2:05\s?PM/i);
  });

  it('__WORKFORT_HOUR_CYCLE__ wins over <html data-hour-cycle>', () => {
    (window as any).__WORKFORT_HOUR_CYCLE__ = 'h23';
    document.documentElement.dataset.hourCycle = 'h12';
    expect(readHostHourCycle()).toBe('h23');
  });

  it('falls back to WorkFortAndroid when no host value is set', () => {
    (window as any).WorkFortAndroid = { is24HourFormat: () => true };
    expect(readHostHourCycle()).toBe('h23');
    (window as any).WorkFortAndroid = { is24HourFormat: () => false };
    expect(readHostHourCycle()).toBe('h12');
  });

  it('returns undefined with no host hints', () => {
    expect(readHostHourCycle()).toBeUndefined();
  });
});
