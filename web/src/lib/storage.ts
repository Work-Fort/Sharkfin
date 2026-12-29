// SPDX-License-Identifier: Apache-2.0
import { attachmentStorageErrorCode, type AttachmentMediaKind, type AttachmentRetentionMode } from '@workfort/sharkfin-client';
import { changeFailure } from './mention-names';

export const MEDIA_KINDS: readonly { kind: AttachmentMediaKind; label: string }[] = [
  { kind: 'image', label: 'Images' },
  { kind: 'video', label: 'Videos' },
  { kind: 'audio', label: 'Audio' },
  { kind: 'document', label: 'Documents' },
  { kind: 'archive', label: 'Archives' },
  { kind: 'other', label: 'Other' },
];

export const kindLabel = (kind: AttachmentMediaKind): string => MEDIA_KINDS.find((k) => k.kind === kind)?.label ?? 'Other';

const DAY_SECONDS = 86_400;
/** The longest time the server accepts: 100 years of 365 days. */
export const MAX_TTL_SECONDS = 36_500 * DAY_SECONDS;

/** Days as typed, in whole seconds; null when it isn't a time the server accepts. Fractions keep a TTL set elsewhere exact. */
export function daysToSeconds(days: string): number | null {
  const seconds = days.trim() === '' ? NaN : Math.round(Number(days) * DAY_SECONDS);
  return seconds >= 1 && seconds <= MAX_TTL_SECONDS ? seconds : null;
}

export const secondsToDays = (seconds: number): string => String(seconds / DAY_SECONDS);

/** The Fort default in a few words, for a channel that may inherit it. */
export function retentionLabel(p: { mode: AttachmentRetentionMode; ttlSeconds?: number }): string {
  if (p.mode === 'disabled') return 'Off';
  if (p.mode === 'ttl' && p.ttlSeconds) return `Delete after ${Number((p.ttlSeconds / DAY_SECONDS).toFixed(2)).toLocaleString()} days`;
  return 'Unknown';
}

export const STALE_PREVIEW = 'This preview expired or changed. Run a new preview to continue.';

/** Why a storage call failed, for people. */
export function storageFailure(err: unknown, what: string): string {
  switch (attachmentStorageErrorCode(err)) {
    case 'PERMISSION_DENIED':
      return "You don't have permission.";
    case 'NOT_FOUND':
      return 'Channel not found.';
    case 'PREVIEW_STALE':
    case 'IDEMPOTENCY_CONFLICT':
      return STALE_PREVIEW;
    case 'REVISION_CONFLICT':
      return 'The policy changed elsewhere. Reload and try again.';
    case undefined:
      return changeFailure(err, what);
    default:
      return what;
  }
}
