// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import { formatTime, syncHostHourCycle } from '../../src/lib/date';

// Build local ISO-like timestamps for fixed local wall-clock hours so tests stay timezone-independent.
function localISO(hour: number, minute: number): string {
  const d = new Date(2026, 11, 11, hour, minute, 0, 0);
  return d.toISOString();
}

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
    for (const loc of ['en-GB', 'en-CA-u-hc-h23', 'en-US-u-hc-h23']) {
      expect(formatTime(localISO(14, 51), loc)).toBe('14:51');
      expect(formatTime(localISO(9, 5), loc)).toBe('09:05');
    }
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
