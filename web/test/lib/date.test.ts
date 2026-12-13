// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import { formatFullTimestamp, formatTime, syncHostHourCycle } from '../../src/lib/date';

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
