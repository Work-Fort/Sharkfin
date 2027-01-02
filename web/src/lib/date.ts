// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import {
  formatFullTimestamp as sharedFullTimestamp,
  formatHostDate,
  formatLocalizedTimestamp as sharedLocalizedTimestamp,
  getEffectiveHourCycle,
  getEffectiveTimeZone,
  hostDateParts,
  hostDayKey,
  isSameHostDay,
  parseHostLocalDateTime,
  subscribeTimeSettings,
} from '@workfort/ui/time';
import type { HostDateOptions, TimeInput } from '@workfort/ui/time';

/**
 * Chat's times. `@workfort/ui/time` knows the host's time zone and hour format and does the formatting; this makes
 * them reactive and adds the forms that only Chat has.
 */
type Locale = string | string[];

const [settings, setSettings] = createSignal(0);
subscribeTimeSettings(() => setSettings((n) => n + 1));

/** Before AM or PM some engines put a narrow no-break space. Chat has a plain one, so that its times are found and copied as typed. */
const plainSpaces = (text: string) => text.replace(/\u202f/g, ' ');

/** Formats a time. What calls it runs again when the host's time zone or hour format changes. */
function format(input: TimeInput, options: HostDateOptions, locale?: Locale): string {
  settings();
  return plainSpaces(formatHostDate(input, options, locale));
}

/** The time alone, short. */
export function formatTime(iso: string, locale?: Locale): string {
  return format(iso, { timeStyle: 'short' }, locale);
}

/** Full date and time with seconds, for tooltips. */
export function formatFullTimestamp(iso: string, locale?: Locale): string {
  settings();
  return plainSpaces(sharedFullTimestamp(iso, locale));
}

/** Short local form of a timestamp: time, plus date and year only when they differ from now. */
export function formatLocalizedTimestamp(iso: string, locale?: Locale, now: Date = new Date()): string {
  settings();
  return plainSpaces(sharedLocalizedTimestamp(iso, now, locale));
}

/** Full local date, time and zone, followed by the timestamp as written. */
export function formatTimestampTooltip(iso: string, locale?: Locale): string {
  const full = format(
    iso,
    {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: 'numeric',
      minute: '2-digit',
      second: '2-digit',
      timeZoneName: 'short',
    },
    locale,
  );
  return full && `${full} (${iso})`;
}

/** Like formatLocalizedTimestamp, with the month spelled out so it reads well aloud. */
export function formatTimestampForSpeech(iso: string, locale?: Locale, now: Date = new Date()): string {
  settings();
  const options: HostDateOptions = { hour: 'numeric', minute: '2-digit' };
  if (!isSameHostDay(iso, now)) {
    options.month = 'long';
    options.day = 'numeric';
    if (hostDateParts(iso)?.year !== hostDateParts(now)?.year) options.year = 'numeric';
  }
  return format(iso, options, locale);
}

/** Local date and time in the host zone as `2026-12-15-140322`, safe to use in a file name. */
export function formatFileTimestamp(date: Date): string {
  const parts = hostDateParts(date);
  if (!parts) return '';
  const time = [parts.hours, parts.minutes, parts.seconds].map((n) => String(n).padStart(2, '0')).join('');
  return `${hostDayKey(date)}-${time}`;
}

/** The calendar day a moment falls on in the host time zone, as `2026-12-24`. */
export function localDate(date: Date): string {
  settings();
  return hostDayKey(date);
}

/** A calendar date a number of days later. */
export function addDays(date: string, days: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
}

/** The moment a clock in the host time zone shows this date and time (`2026-12-24`, `09:00`). */
export function atLocalTime(date: string, time: string): Date {
  settings();
  return parseHostLocalDateTime(`${date}T${time}`) ?? new Date(NaN);
}

/** A calendar date in words: `Sunday, March 15`. */
export function formatWeekday(date: string, locale?: Locale): string {
  return new Intl.DateTimeFormat(locale, { weekday: 'long', month: 'long', day: 'numeric', timeZone: 'UTC' }).format(
    new Date(`${date}T00:00:00Z`),
  );
}

/** When something ends: `3:00 PM`, `tomorrow at 9:00 AM` or `March 15 at 9:00 AM`. */
export function formatUntil(iso: string, now: Date = new Date()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const time = formatTime(iso);
  const day = localDate(at);
  const today = localDate(now);
  if (day === today) return time;
  return `${day === addDays(today, 1) ? 'tomorrow' : formatDateLabel(iso, undefined, now)} at ${time}`;
}

/** Returns true if two ISO timestamps fall on the same calendar day in the host time zone. */
export function isSameDay(a: string, b: string): boolean {
  settings();
  return isSameHostDay(a, b);
}

/** Formats an ISO timestamp string as "Today", "Yesterday", or a date label, by host-time-zone calendar day. */
export function formatDateLabel(iso: string, locale: Locale = [], now: Date = new Date()): string {
  settings();
  const day = hostDateParts(iso);
  const today = hostDateParts(now);
  if (!day || !today) return '';
  // Calendar days in UTC arithmetic, so that no zone's rules apply between them.
  const daysAgo = (Date.UTC(today.year, today.month - 1, today.day) - Date.UTC(day.year, day.month - 1, day.day)) / 86_400_000;
  if (daysAgo === 0) return 'Today';
  if (daysAgo === 1) return 'Yesterday';
  return format(iso, { month: 'long', day: 'numeric', ...(day.year !== today.year && { year: 'numeric' }) }, locale);
}

/**
 * The time zone name to group statistics in: the host's or the browser's. The server reads names only, so a host's
 * offset of whole hours gets its name (`-06:00` is `Etc/GMT+6`), and any other offset is skipped.
 */
export function statsTimeZone(): string {
  settings();
  const host = getEffectiveTimeZone();
  const offset = host && /^([+-])(\d{2}):?(\d{2})$/.exec(host);
  if (host && !offset) return host;
  if (offset && offset[3] === '00' && Number(offset[2]) <= 12) {
    const hours = Number(offset[2]);
    return hours === 0 ? 'UTC' : `Etc/GMT${offset[1] === '-' ? '+' : '-'}${hours}`;
  }
  return new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
}

/** A calendar date (`2026-12-24`) as a short month and day, whatever the time zone. */
export function formatCalendarDate(date: string, locale?: Locale): string {
  return new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(new Date(`${date}T00:00:00Z`));
}

/** An hour of the day (0 to 23) as `3 PM` or `15:00`, in the host's hour format. It is no moment, so it has no time zone. */
export function formatHourOfDay(hour: number, locale?: Locale): string {
  settings();
  const opts: Intl.DateTimeFormatOptions = { hour: 'numeric', timeZone: 'UTC', hourCycle: getEffectiveHourCycle() };
  let formatter = new Intl.DateTimeFormat(locale, opts);
  if (!formatter.resolvedOptions().hour12) {
    formatter = new Intl.DateTimeFormat(locale, { ...opts, minute: '2-digit' });
  }
  return formatter
    .format(new Date(Date.UTC(2026, 0, 1, hour)))
    .replace(/\b([ap])\.?m\.?(?=\s|$)/gi, (_, p: string) => `${p.toUpperCase()}M`);
}

/** Derives 1-2 uppercase initials from a username or display name. */
export function initialsFor(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return '?';
  const parts = trimmed.split(/[-_.\s]+/).filter(Boolean);
  if (parts.length >= 2) {
    return (parts[0][0] + parts[1][0]).toUpperCase();
  }
  return trimmed.slice(0, 2).toUpperCase();
}
