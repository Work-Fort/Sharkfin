// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { parseTimestamp } from './timestamps';

export type HourCycleOverride = 'h23' | 'h12';

interface WorkFortWindow extends Window {
  WorkFortAndroid?: {
    is24HourFormat?: () => boolean;
  };
  __WORKFORT_HOUR_CYCLE__?: string;
}

function normalizeHourCycle(val: unknown): HourCycleOverride | undefined {
  return val === 'h23' || val === 'h12' ? val : undefined;
}

/** Reads Scope's Android 24h clock hints if present; returns undefined on standard browsers/desktop. */
export function readHostHourCycle(): HourCycleOverride | undefined {
  if (typeof window !== 'undefined') {
    const w = window as WorkFortWindow;
    const is24 = w.WorkFortAndroid?.is24HourFormat?.();
    if (typeof is24 === 'boolean') {
      return is24 ? 'h23' : 'h12';
    }
    const globalHC = normalizeHourCycle(w.__WORKFORT_HOUR_CYCLE__);
    if (globalHC) return globalHC;
  }
  if (typeof document !== 'undefined') {
    const attrHC = normalizeHourCycle(document.documentElement?.dataset?.hourCycle);
    if (attrHC) return attrHC;
  }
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

function normalizeMeridiem(raw: string): string {
  return raw.replace(/\b([ap])\.?m\.?(?=\s|$)/gi, (_, p: string) => `${p.toUpperCase()}M`);
}

/** Formats an ISO timestamp string in locale short time format without dotted AM/PM markers, honoring host 12h/24h overrides. */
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
  return normalizeMeridiem(date.toLocaleTimeString(locale, opts));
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
  return normalizeMeridiem(date.toLocaleString(locale, opts));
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
  if (date.toDateString() === now.toDateString()) {
    return normalizeMeridiem(date.toLocaleTimeString(locale, opts));
  }
  opts.month = month;
  opts.day = 'numeric';
  if (date.getFullYear() !== now.getFullYear()) opts.year = 'numeric';
  return normalizeMeridiem(date.toLocaleString(locale, opts));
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
  return `${normalizeMeridiem(date.toLocaleString(locale, opts))} (${iso})`;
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

/** Returns true if two ISO timestamps fall on the same local calendar day. */
export function isSameDay(a: string, b: string): boolean {
  const da = new Date(a);
  const db = new Date(b);
  if (Number.isNaN(da.getTime()) || Number.isNaN(db.getTime())) return false;
  return (
    da.getFullYear() === db.getFullYear() &&
    da.getMonth() === db.getMonth() &&
    da.getDate() === db.getDate()
  );
}

/** Formats an ISO timestamp string as "Today", "Yesterday", or a short date label. */
export function formatDateLabel(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';

  const now = new Date();
  if (isSameDay(iso, now.toISOString())) return 'Today';

  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (isSameDay(iso, yesterday.toISOString())) return 'Yesterday';

  const opts: Intl.DateTimeFormatOptions = { month: 'long', day: 'numeric' };
  if (date.getFullYear() !== now.getFullYear()) {
    opts.year = 'numeric';
  }
  return date.toLocaleDateString([], opts);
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
