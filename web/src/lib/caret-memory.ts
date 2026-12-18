// SPDX-License-Identifier: Apache-2.0

/**
 * Where the writer's caret was in the composer, kept outside the component: a host shell such as
 * Scope can unmount and remount Chat, and the composer then comes back with the saved draft but
 * would put the caret at its end (#sharkfin#1571). In memory only, for one channel at a time.
 */
export interface CaretRecord {
  channel: string;
  value: string;
  start: number;
  end: number;
}

let record: CaretRecord | null = null;

export function rememberCaret(next: CaretRecord): void {
  record = next.channel ? { ...next } : null;
}

/** The caret recorded for this channel, if the draft is still the one it was recorded with. */
export function recordedCaret(channel: string, value: string): { start: number; end: number } | null {
  if (!record || record.channel !== channel || record.value !== value) return null;
  const start = Math.max(0, Math.min(record.start, value.length));
  const end = Math.max(start, Math.min(record.end, value.length));
  return { start, end };
}

/** Forgets the caret: for this channel only when one is named. */
export function forgetCaret(channel?: string): void {
  if (!channel || record?.channel === channel) record = null;
}

export function resetCaretMemory(): void {
  record = null;
}
