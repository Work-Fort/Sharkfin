// SPDX-License-Identifier: Apache-2.0
// What a status can be set to: the suggestions, and when it is cleared.
import { addDays, atLocalTime, formatTime, formatWeekday, localDate } from './date';

/** `''`: not cleared. `1h` and `24h` come with a suggestion only; `date` is a date and time of the person's own. */
export type ClearAfter = '' | '1h' | '24h' | 'today' | 'tomorrow' | 'week' | 'month' | 'date';

export const SUGGESTED_TIMES: Partial<Record<ClearAfter, string>> = { '1h': '1 hour', '24h': '24 hours' };

export interface StatusSuggestion {
  emoji: string;
  text: string;
  clearAfter: ClearAfter;
}

export const STATUS_SUGGESTIONS: readonly StatusSuggestion[] = [
  { emoji: '📅', text: 'In a meeting', clearAfter: '1h' },
  { emoji: '🍜', text: 'Lunch', clearAfter: '1h' },
  { emoji: '🤒', text: 'Out sick', clearAfter: '24h' },
  { emoji: '🌴', text: 'On vacation', clearAfter: '' },
];

/** As the server's limit. */
export const MAX_STATUS_LENGTH = 100;

/** The Sunday that ends the week of a date. */
function endOfWeek(date: string): string {
  const weekday = new Date(`${date}T00:00:00Z`).getUTCDay();
  return addDays(date, (7 - weekday) % 7);
}

function endOfMonth(date: string): string {
  const [year, month] = date.split('-').map(Number);
  return new Date(Date.UTC(year!, month!, 0)).toISOString().slice(0, 10);
}

/** The choices in the list, with the last day of the longer ones. */
export function clearAfterChoices(now: Date): Array<{ value: ClearAfter; label: string; detail?: string }> {
  const today = localDate(now);
  const nine = atLocalTime(addDays(today, 1), '09:00').toISOString();
  return [
    { value: 'today', label: 'Today' },
    { value: 'tomorrow', label: `Tomorrow at ${formatTime(nine)}` },
    { value: 'week', label: 'This week', detail: formatWeekday(endOfWeek(today)) },
    { value: 'month', label: 'This month', detail: formatWeekday(endOfMonth(today)) },
  ];
}

/** When a status set now is cleared. `date` has a moment of its own, so it is not one of these. */
export function clearAt(choice: Exclude<ClearAfter, 'date'>, now: Date): Date | undefined {
  const today = localDate(now);
  const midnightAfter = (date: string) => atLocalTime(addDays(date, 1), '00:00');
  switch (choice) {
    case '':
      return undefined;
    case '1h':
      return new Date(now.getTime() + 3_600_000);
    case '24h':
      return new Date(now.getTime() + 24 * 3_600_000);
    case 'today':
      return midnightAfter(today);
    case 'tomorrow':
      return atLocalTime(addDays(today, 1), '09:00');
    case 'week':
      return midnightAfter(endOfWeek(today));
    case 'month':
      return midnightAfter(endOfMonth(today));
  }
}

/** A typed time of day as `HH:MM`: `8:45 AM`, `8.45pm`, `9 am`, `20:45`. Undefined when it is none. */
export function parseTimeOfDay(text: string): string | undefined {
  const m = /^(\d{1,2})(?:[:.](\d{2}))?\s*(?:([ap])\.?\s?m?\.?)?$/i.exec(text.trim());
  if (!m) return undefined;
  let hour = Number(m[1]);
  const minute = Number(m[2] ?? 0);
  const half = m[3]?.toLowerCase();
  // A bare "9" may be either half of the day.
  if (minute > 59 || (!half && m[2] === undefined)) return undefined;
  if (half) {
    if (hour < 1 || hour > 12) return undefined;
    hour = (hour % 12) + (half === 'p' ? 12 : 0);
  }
  return hour > 23 ? undefined : `${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}`;
}
