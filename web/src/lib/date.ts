// SPDX-License-Identifier: Apache-2.0
import { createSignal, flush } from 'solid-js';
import { parseTimestamp } from './timestamps';

export type HourCycleOverride = 'h23' | 'h12';

interface WorkFortWindow extends Window {
  WorkFortAndroid?: {
    is24HourFormat?: () => boolean;
  };
  __WORKFORT_HOUR_CYCLE__?: string;
  __WORKFORT_TIME_ZONE__?: string;
  __WORKFORT_TIME_ZONE_OFFSETS__?: unknown;
}

function normalizeHourCycle(val: unknown): HourCycleOverride | undefined {
  return val === 'h23' || val === 'h12' ? val : undefined;
}

/**
 * Reads the host (Scope) hour-cycle preference. Precedence: window.__WORKFORT_HOUR_CYCLE__,
 * then <html data-hour-cycle>, then WorkFortAndroid.is24HourFormat() as a fallback.
 * Returns undefined on standard browsers/desktop with no host hints.
 */
export function readHostHourCycle(): HourCycleOverride | undefined {
  const w = typeof window !== 'undefined' ? (window as WorkFortWindow) : undefined;
  const globalHC = normalizeHourCycle(w?.__WORKFORT_HOUR_CYCLE__);
  if (globalHC) return globalHC;
  if (typeof document !== 'undefined') {
    const attrHC = normalizeHourCycle(document.documentElement?.dataset?.hourCycle);
    if (attrHC) return attrHC;
  }
  const is24 = w?.WorkFortAndroid?.is24HourFormat?.();
  if (typeof is24 === 'boolean') return is24 ? 'h23' : 'h12';
  return undefined;
}

const [hostHourCycle, setHostHourCycle] = createSignal<HourCycleOverride | undefined>(readHostHourCycle());

if (typeof window !== 'undefined') {
  window.addEventListener('workfort:hour-cycle', (ev: Event) => {
    const detail = (ev as CustomEvent<{ hourCycle?: string; is24Hour?: boolean }>).detail;
    const next =
      normalizeHourCycle(detail?.hourCycle) ??
      (typeof detail?.is24Hour === 'boolean' ? (detail.is24Hour ? 'h23' : 'h12') : undefined) ??
      readHostHourCycle();
    setHostHourCycle(next);
  });
}

/** Synchronizes the reactive hour-cycle signal from host globals (primarily for tests). */
export function syncHostHourCycle(): void {
  setHostHourCycle(readHostHourCycle());
  flush();
}

const supportedTimeZones = new Map<string, boolean>();

function isSupportedTimeZone(tz: string): boolean {
  let ok = supportedTimeZones.get(tz);
  if (ok === undefined) {
    try {
      new Intl.DateTimeFormat('en-US', { timeZone: tz });
      ok = true;
    } catch {
      ok = false;
    }
    supportedTimeZones.set(tz, ok);
  }
  return ok;
}

/** Returns a usable IANA zone or offset string (`Etc/GMT+6`, `+05:30`), or undefined if absent or unsupported. */
function normalizeTimeZone(val: unknown): string | undefined {
  if (typeof val !== 'string') return undefined;
  const tz = val.trim();
  return tz && isSupportedTimeZone(tz) ? tz : undefined;
}

/**
 * Reads Scope's time-zone override (`window.__WORKFORT_TIME_ZONE__`, then `<html data-time-zone>`).
 * Scope sets it only when the WebView's zone rules disagree with the system; undefined means the default zone.
 */
export function readHostTimeZone(): string | undefined {
  if (typeof window !== 'undefined') {
    const globalTZ = normalizeTimeZone((window as WorkFortWindow).__WORKFORT_TIME_ZONE__);
    if (globalTZ) return globalTZ;
  }
  if (typeof document !== 'undefined') {
    const attrTZ = normalizeTimeZone(document.documentElement?.dataset?.timeZone);
    if (attrTZ) return attrTZ;
  }
  return undefined;
}

/** `offsetMinutes` is local time minus UTC (the opposite sign to `Date.getTimezoneOffset()`), from `fromUtcMs` on. */
export interface TimeZoneOffset {
  fromUtcMs: number;
  offsetMinutes: number;
}

const MAX_OFFSET_MINUTES = 1080;

/** Returns a copy of Scope's offset list, or undefined if it is absent, empty or has any invalid entry. */
function normalizeTimeZoneOffsets(val: unknown): TimeZoneOffset[] | undefined {
  if (!Array.isArray(val) || val.length === 0) return undefined;
  const offsets: TimeZoneOffset[] = [];
  let previous = -Infinity;
  for (const entry of val) {
    const { fromUtcMs, offsetMinutes } = (entry ?? {}) as Partial<TimeZoneOffset>;
    if (typeof fromUtcMs !== 'number' || !Number.isFinite(fromUtcMs) || fromUtcMs < previous) return undefined;
    if (typeof offsetMinutes !== 'number' || !(Math.abs(offsetMinutes) <= MAX_OFFSET_MINUTES)) return undefined;
    offsets.push({ fromUtcMs, offsetMinutes });
    previous = fromUtcMs;
  }
  return offsets;
}

/**
 * Reads the system's UTC offsets over time from Scope (`window.__WORKFORT_TIME_ZONE_OFFSETS__`).
 * When present, they take the place of the single time-zone override, which is only right for today.
 */
export function readHostTimeZoneOffsets(): TimeZoneOffset[] | undefined {
  if (typeof window === 'undefined') return undefined;
  return normalizeTimeZoneOffsets((window as WorkFortWindow).__WORKFORT_TIME_ZONE_OFFSETS__);
}

const [hostTimeZone, setHostTimeZone] = createSignal<string | undefined>(readHostTimeZone());
const [hostOffsets, setHostOffsets] = createSignal<TimeZoneOffset[] | undefined>(readHostTimeZoneOffsets());

if (typeof window !== 'undefined') {
  window.addEventListener('workfort:time-zone', (ev: Event) => {
    const detail = (ev as CustomEvent<{ timeZone?: string; offsets?: unknown } | null>).detail;
    setHostTimeZone(normalizeTimeZone(detail?.timeZone) ?? readHostTimeZone());
    // An invalid list in the event means "use the single value", not "use an older list".
    setHostOffsets(
      detail?.offsets === undefined ? readHostTimeZoneOffsets() : normalizeTimeZoneOffsets(detail.offsets),
    );
  });
}

/** Synchronizes the reactive time-zone signals from host globals (primarily for tests). */
export function syncHostTimeZone(): void {
  setHostTimeZone(readHostTimeZone());
  setHostOffsets(readHostTimeZoneOffsets());
  flush();
}

/** The offset in force at a moment. The first entry also covers all earlier times. */
function offsetAt(offsets: TimeZoneOffset[], date: Date): number {
  const ms = date.getTime();
  let current = offsets[0];
  for (const entry of offsets) {
    if (entry.fromUtcMs > ms) break;
    current = entry;
  }
  return current.offsetMinutes;
}

/** Splits an offset into a sign, whole hours and two-digit minutes. */
function offsetFields(offsetMinutes: number): { sign: string; hours: number; minutes: string } {
  const total = Math.round(Math.abs(offsetMinutes));
  return {
    sign: offsetMinutes < 0 ? '-' : '+',
    hours: Math.floor(total / 60),
    minutes: String(total % 60).padStart(2, '0'),
  };
}

/** The offset as a time zone such as `+05:30`, or undefined if this engine cannot format in it. */
function offsetZone(offsetMinutes: number): string | undefined {
  if (!Number.isInteger(offsetMinutes)) return undefined;
  const { sign, hours, minutes } = offsetFields(offsetMinutes);
  const timeZone = `${sign}${String(hours).padStart(2, '0')}:${minutes}`;
  return isSupportedTimeZone(timeZone) ? timeZone : undefined;
}

/** How long a formatter is reused: one without a time zone keeps the system's zone and language from when it was made. */
const FORMATTER_MAX_AGE_MS = 60_000;
const formatters = new Map<string, Intl.DateTimeFormat>();
let formattersSince = -Infinity;

/** A formatter for these options. Making one takes far longer than using it, and a channel needs several per message. */
function formatterFor(locale: string | string[] | undefined, opts: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const now = performance.now();
  if (now - formattersSince > FORMATTER_MAX_AGE_MS) {
    formatters.clear();
    formattersSince = now;
  }
  const key = JSON.stringify([locale, opts]);
  let formatter = formatters.get(key);
  if (!formatter) formatters.set(key, (formatter = new Intl.DateTimeFormat(locale, opts)));
  return formatter;
}

type Formatted<T> = (formatter: Intl.DateTimeFormat, date: Date) => T;

/**
 * Runs `use` at a fixed UTC offset. Engines without offset time zones, and offsets that are not whole minutes,
 * get a UTC formatter and a moment shifted so that its UTC fields read as local time.
 */
function atOffset<T>(
  date: Date,
  locale: string | string[] | undefined,
  opts: Intl.DateTimeFormatOptions,
  offsetMinutes: number,
  use: Formatted<T>,
): T {
  const timeZone = offsetZone(offsetMinutes);
  if (timeZone) return use(formatterFor(locale, { ...opts, timeZone }), date);
  const shifted = new Date(date.getTime() + offsetMinutes * 60_000);
  return use(formatterFor(locale, { ...opts, timeZone: 'UTC' }), shifted);
}

/**
 * Runs `use` with the host's offset for that date, or else its single time zone. If the engine rejects either
 * with a RangeError, runs it again in the default zone rather than breaking rendering.
 */
function inHostZone<T>(
  date: Date,
  locale: string | string[] | undefined,
  opts: Intl.DateTimeFormatOptions,
  use: Formatted<T>,
): T {
  const offsets = hostOffsets();
  const timeZone = hostTimeZone();
  try {
    if (offsets) return atOffset(date, locale, opts, offsetAt(offsets, date), use);
    if (timeZone) return use(formatterFor(locale, { ...opts, timeZone }), date);
  } catch (err) {
    if (!(err instanceof RangeError)) throw err;
  }
  return use(formatterFor(locale, opts), date);
}

function formatInHostZone(date: Date, locale: string | string[] | undefined, opts: Intl.DateTimeFormatOptions): string {
  const offsets = hostOffsets();
  if (opts.timeZoneName && offsets) {
    const offsetMinutes = offsetAt(offsets, date);
    if (!offsetZone(offsetMinutes)) {
      // The shifted moment is formatted in UTC, so name the real offset instead.
      const { sign, hours, minutes } = offsetFields(offsetMinutes);
      const name = `GMT${sign}${hours}${minutes === '00' ? '' : `:${minutes}`}`;
      return `${formatInHostZone(date, locale, { ...opts, timeZoneName: undefined })} ${name}`;
    }
  }
  return inHostZone(date, locale, opts, (formatter, d) => formatter.format(d));
}

const DAY_PARTS: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'numeric', day: 'numeric' };
const DAY_LOCALE = 'en-US-u-ca-gregory-nu-latn';

type CalendarDay = { year: number; month: number; day: number };

/** The (year, month, day) a moment falls on in the host time zone, not the WebView's local zone. */
function calendarDay(date: Date): CalendarDay {
  const parts = inHostZone(date, DAY_LOCALE, DAY_PARTS, (formatter, d) => formatter.formatToParts(d));
  const get = (type: string) => Number(parts.find((p) => p.type === type)?.value);
  return { year: get('year'), month: get('month'), day: get('day') };
}

/** Local date and time in the host zone as `2026-12-15-140322`, safe to use in a file name. */
export function formatFileTimestamp(date: Date): string {
  const opts: Intl.DateTimeFormatOptions = {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  };
  const parts = inHostZone(date, DAY_LOCALE, opts, (formatter, d) => formatter.formatToParts(d));
  const get = (type: string) => parts.find((p) => p.type === type)?.value ?? '';
  return `${get('year')}-${get('month')}-${get('day')}-${get('hour')}${get('minute')}${get('second')}`;
}

function sameDay(a: CalendarDay, b: CalendarDay): boolean {
  return a.year === b.year && a.month === b.month && a.day === b.day;
}

function normalizeMeridiem(raw: string): string {
  return raw.replace(/\b([ap])\.?m\.?(?=\s|$)/gi, (_, p: string) => `${p.toUpperCase()}M`);
}

/** Formats an ISO timestamp string in locale short time format without dotted AM/PM markers, honoring host 12h/24h and time-zone overrides. */
export function formatTime(
  iso: string,
  locale?: string | string[],
  hourCycleOverride?: HourCycleOverride,
): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  const hc = hourCycleOverride ?? hostHourCycle();
  const opts: Intl.DateTimeFormatOptions = hc
    ? { timeStyle: 'short', hourCycle: hc }
    : { timeStyle: 'short' };
  return normalizeMeridiem(formatInHostZone(date, locale, opts));
}

/** Formats an ISO timestamp string with full date and time including seconds for tooltip hover display. */
export function formatFullTimestamp(
  iso: string,
  locale?: string | string[],
  hourCycleOverride?: HourCycleOverride,
): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  const hc = hourCycleOverride ?? hostHourCycle();
  const opts: Intl.DateTimeFormatOptions = hc
    ? { dateStyle: 'medium', timeStyle: 'medium', hourCycle: hc }
    : { dateStyle: 'medium', timeStyle: 'medium' };
  return normalizeMeridiem(formatInHostZone(date, locale, opts));
}

function formatRelativeDate(
  date: Date,
  month: 'short' | 'long',
  locale: string | string[] | undefined,
  hourCycleOverride: HourCycleOverride | undefined,
  now: Date,
): string {
  const hc = hourCycleOverride ?? hostHourCycle();
  const opts: Intl.DateTimeFormatOptions = { hour: 'numeric', minute: '2-digit' };
  if (hc) opts.hourCycle = hc;
  const day = calendarDay(date);
  const today = calendarDay(now);
  if (sameDay(day, today)) {
    return normalizeMeridiem(formatInHostZone(date, locale, opts));
  }
  opts.month = month;
  opts.day = 'numeric';
  if (day.year !== today.year) opts.year = 'numeric';
  return normalizeMeridiem(formatInHostZone(date, locale, opts));
}

/** Short local form of a timestamp written in a message: time, plus date and year only when they differ from now. */
export function formatLocalizedTimestamp(
  iso: string,
  locale?: string | string[],
  hourCycleOverride?: HourCycleOverride,
  now: Date = new Date(),
): string {
  const date = parseTimestamp(iso);
  return date ? formatRelativeDate(date, 'short', locale, hourCycleOverride, now) : '';
}

/** Full local date, time and zone, followed by the timestamp as written. */
export function formatTimestampTooltip(
  iso: string,
  locale?: string | string[],
  hourCycleOverride?: HourCycleOverride,
): string {
  const date = parseTimestamp(iso);
  if (!date) return '';
  const hc = hourCycleOverride ?? hostHourCycle();
  const opts: Intl.DateTimeFormatOptions = {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
    timeZoneName: 'short',
  };
  if (hc) opts.hourCycle = hc;
  return `${normalizeMeridiem(formatInHostZone(date, locale, opts))} (${iso})`;
}

/** Like formatLocalizedTimestamp, with the month spelled out so it reads well aloud. */
export function formatTimestampForSpeech(
  iso: string,
  locale?: string | string[],
  hourCycleOverride?: HourCycleOverride,
  now: Date = new Date(),
): string {
  const date = parseTimestamp(iso);
  return date ? formatRelativeDate(date, 'long', locale, hourCycleOverride, now) : '';
}

/** Returns true if two ISO timestamps fall on the same calendar day in the host time zone. */
export function isSameDay(a: string, b: string): boolean {
  const da = new Date(a);
  const db = new Date(b);
  if (Number.isNaN(da.getTime()) || Number.isNaN(db.getTime())) return false;
  return sameDay(calendarDay(da), calendarDay(db));
}

/** Formats an ISO timestamp string as "Today", "Yesterday", or a date label, by host-time-zone calendar day. */
export function formatDateLabel(iso: string, locale: string | string[] = [], now: Date = new Date()): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';

  const day = calendarDay(date);
  const today = calendarDay(now);
  if (sameDay(day, today)) return 'Today';

  // Step back one calendar day in UTC arithmetic so the WebView's local zone rules never apply.
  const y = new Date(Date.UTC(today.year, today.month - 1, today.day - 1));
  const yesterday = { year: y.getUTCFullYear(), month: y.getUTCMonth() + 1, day: y.getUTCDate() };
  if (sameDay(day, yesterday)) return 'Yesterday';

  const opts: Intl.DateTimeFormatOptions = { month: 'long', day: 'numeric' };
  if (day.year !== today.year) opts.year = 'numeric';
  return formatInHostZone(date, locale, opts);
}

/**
 * The time zone name to group statistics in: Scope's override or the browser's zone. The server reads names
 * only, so an override that is an offset (`+05:30`) is skipped.
 */
export function statsTimeZone(): string {
  const host = hostTimeZone();
  if (host && !/^[+-]/.test(host)) return host;
  return new Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
}

/** A calendar date (`2026-12-24`) as a short month and day, whatever the time zone. */
export function formatCalendarDate(date: string, locale?: string | string[]): string {
  return new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(new Date(`${date}T00:00:00Z`));
}

/** An hour of the day (0 to 23) as `3 PM` or `15:00`, honoring the host 12h/24h override. */
export function formatHourOfDay(hour: number, locale?: string | string[]): string {
  const opts: Intl.DateTimeFormatOptions = { hour: 'numeric', timeZone: 'UTC' };
  const hc = hostHourCycle();
  if (hc) opts.hourCycle = hc;
  let formatter = new Intl.DateTimeFormat(locale, opts);
  if (!formatter.resolvedOptions().hour12) {
    formatter = new Intl.DateTimeFormat(locale, { ...opts, minute: '2-digit' });
  }
  return normalizeMeridiem(formatter.format(new Date(Date.UTC(2026, 0, 1, hour))));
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
