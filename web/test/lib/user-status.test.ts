import { afterEach, describe, expect, it } from 'vitest';
import { atLocalTime, formatUntil, localDate } from '../../src/lib/date';
import { clearAfterChoices, clearAt, parseTimeOfDay } from '../../src/lib/user-status';
import { syncHostTime } from '../helpers';

const w = window as unknown as { __WORKFORT_TIME_ZONE__?: string };
function zone(name?: string) {
  if (name) w.__WORKFORT_TIME_ZONE__ = name;
  else delete w.__WORKFORT_TIME_ZONE__;
  syncHostTime();
}
afterEach(() => zone());

describe('when a status is cleared', () => {
  it('ends days, weeks and months at midnight where the person is', () => {
    zone('America/Chicago');
    // Tuesday evening there, Wednesday in UTC.
    const now = new Date('2026-03-11T02:30:00Z');
    const at = (c: Parameters<typeof clearAt>[0]) => clearAt(c, now)?.toISOString();
    expect(at('')).toBeUndefined();
    expect(at('1h')).toBe('2026-03-11T03:30:00.000Z');
    expect(at('24h')).toBe('2026-03-12T02:30:00.000Z');
    expect(at('today')).toBe('2026-03-11T05:00:00.000Z');
    expect(at('tomorrow')).toBe('2026-03-11T14:00:00.000Z');
    expect(at('week')).toBe('2026-03-16T05:00:00.000Z');
    expect(at('month')).toBe('2026-04-01T05:00:00.000Z');
    expect(clearAfterChoices(now).map((c) => c.detail)).toEqual([undefined, undefined, 'Sunday, March 15', 'Tuesday, March 31']);
  });

  it('ends the week today on a Sunday, and the year in December', () => {
    zone('UTC');
    expect(clearAt('week', new Date('2026-03-15T12:00:00Z'))?.toISOString()).toBe('2026-03-16T00:00:00.000Z');
    expect(clearAt('month', new Date('2026-12-31T12:00:00Z'))?.toISOString()).toBe('2027-01-01T00:00:00.000Z');
  });

  it('keeps the time of day over a clock change', () => {
    zone('America/Chicago');
    expect(atLocalTime('2026-03-07', '09:00').toISOString()).toBe('2026-03-07T15:00:00.000Z');
    expect(atLocalTime('2026-03-08', '09:00').toISOString()).toBe('2026-03-08T14:00:00.000Z');
    expect(atLocalTime('2026-11-01', '00:00').toISOString()).toBe('2026-11-01T05:00:00.000Z');
    expect(atLocalTime('2026-11-02', '00:00').toISOString()).toBe('2026-11-02T06:00:00.000Z');
    expect(localDate(new Date('2026-03-11T02:30:00Z'))).toBe('2026-03-10');
  });

  it('says until when', () => {
    zone('UTC');
    const now = new Date('2026-03-10T12:00:00Z');
    expect(formatUntil('2026-03-10T15:00:00Z', now)).toMatch(/^3:00\sPM$/);
    expect(formatUntil('2026-03-11T09:00:00Z', now)).toMatch(/^tomorrow at 9:00\sAM$/);
    expect(formatUntil('2026-03-16T00:00:00Z', now)).toMatch(/^March 16 at 12:00\sAM$/);
  });
});

describe('parseTimeOfDay', () => {
  it.each([
    ['8:45 AM', '08:45'], ['8:45\u202fPM', '20:45'], ['12:00 am', '00:00'], ['12 pm', '12:00'], ['9 am', '09:00'],
    ['8.45pm', '20:45'], ['20:45', '20:45'], ['0:05', '00:05'], ['9:00 a.m.', '09:00'],
  ])('reads %s', (text, time) => expect(parseTimeOfDay(text)).toBe(time));
  it.each(['', '9', '25:00', '9:60', '13:00 PM', '0 am', 'noon', '8:4'])('refuses %j', (text) => expect(parseTimeOfDay(text)).toBeUndefined());
});
