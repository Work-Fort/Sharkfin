// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { parseTimestamp } from './timestamps';

export type HourCycleOverride = 'h23' | 'h12';

interface WorkFortWindow extends Window {
  WorkFortAndroid?: {
    is24HourFormat?: () => boolean;
  };
  __WORKFORT_HOUR_CYCLE__?: string;
  __WORKFORT_TIME_ZONE__?: string;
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

const [hostTimeZone, setHostTimeZone] = createSignal<string | undefined>(readHostTimeZone());

if (typeof window !== 'undefined') {
  window.addEventListener('workfort:time-zone', (ev: Event) => {
    const detail = (ev as CustomEvent<{ timeZone?: string } | null>).detail;
    setHostTimeZone(normalizeTimeZone(detail?.timeZone) ?? readHostTimeZone());
  });
}

/** Synchronizes the reactive time-zone signal from host globals (primarily for tests). */
export function syncHostTimeZone(): void {
  setHostTimeZone(readHostTimeZone());
}

/**
 * Formats with the host time zone applied. If the engine rejects the zone with a RangeError,
 * formats again in the default zone rather than breaking rendering.
 */
function formatInHostZone(date: Date, locale: string | string[] | undefined, opts: Intl.DateTimeFormatOptions): string {
  const timeZone = hostTimeZone();
  if (timeZone) {
    try {
      return new Intl.DateTimeFormat(locale, { ...opts, timeZone }).format(date);
    } catch (err) {
      if (!(err instanceof RangeError)) throw err;
    }
  }
  return new Intl.DateTimeFormat(locale, opts).format(date);
}

const DAY_PARTS: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'numeric', day: 'numeric' };
const DAY_LOCALE = 'en-US-u-ca-gregory-nu-latn';

type CalendarDay = { year: number; month: number; day: number };

function partsToDay(parts: Intl.DateTimeFormatPart[]): CalendarDay {
  const get = (type: string) => Number(parts.find((p) => p.type === type)?.value);
  return { year: get('year'), month: get('month'), day: get('day') };
}

/** The (year, month, day) a moment falls on in the host time zone, not the WebView's local zone. */
function calendarDay(date: Date): CalendarDay {
  const timeZone = hostTimeZone();
  if (timeZone) {
    try {
      return partsToDay(new Intl.DateTimeFormat(DAY_LOCALE, { ...DAY_PARTS, timeZone }).formatToParts(date));
    } catch (err) {
      if (!(err instanceof RangeError)) throw err;
    }
  }
  return partsToDay(new Intl.DateTimeFormat(DAY_LOCALE, DAY_PARTS).formatToParts(date));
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
