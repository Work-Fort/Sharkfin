// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { formatTime } from '../../src/lib/date';

// Build local ISO-like timestamps for fixed local wall-clock hours so tests stay timezone-independent.
function localISO(hour: number, minute: number): string {
  const d = new Date(2026, 11, 11, hour, minute, 0, 0);
  return d.toISOString();
}

describe('formatTime', () => {
  it('omits leading zero in 12-hour AM/PM locales', () => {
    const afternoon = formatTime(localISO(14, 51), 'en-US');
    expect(afternoon).toMatch(/^2:51/);
    expect(afternoon).not.toMatch(/^02:51/);
    expect(afternoon.toLowerCase()).toContain('pm');

    const afternoonCA = formatTime(localISO(14, 51), 'en-CA');
    expect(afternoonCA).toMatch(/^2:51/);
    expect(afternoonCA).not.toMatch(/^02:51/);
    expect(afternoonCA.toLowerCase()).toContain('p.m.');

    const morning = formatTime(localISO(9, 5), 'en-US');
    expect(morning).toMatch(/^9:05/);
    expect(morning).not.toMatch(/^09:05/);
    expect(morning.toLowerCase()).toContain('am');
  });

  it('uses zero-padded 24-hour format without AM/PM when locale or hourCycle is 24h', () => {
    for (const loc of ['en-GB', 'en-CA-u-hc-h23', 'en-US-u-hc-h23']) {
      expect(formatTime(localISO(14, 51), loc)).toBe('14:51');
      expect(formatTime(localISO(9, 5), loc)).toBe('09:05');
    }
  });

  it('returns empty string for invalid timestamps', () => {
    expect(formatTime('not-a-date')).toBe('');
  });
});
