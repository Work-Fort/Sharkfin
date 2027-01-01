// SPDX-License-Identifier: Apache-2.0
import { attachmentStorageErrorCode, type AttachmentMediaKind, type AttachmentRetentionMode } from '@workfort/sharkfin-client';
import { changeFailure } from './mention-names';

/** In the order that bars and legends show them. Each has its own color, `sf-storage__color--<kind>`. */
export const MEDIA_KINDS: readonly { kind: AttachmentMediaKind; label: string }[] = [
  { kind: 'video', label: 'Videos' },
  { kind: 'image', label: 'Images' },
  { kind: 'archive', label: 'Archives' },
  { kind: 'document', label: 'Documents' },
  { kind: 'audio', label: 'Audio' },
  { kind: 'other', label: 'Other' },
];

export const filesText = (count: number): string => `${count.toLocaleString()} ${count === 1 ? 'file' : 'files'}`;

const DAY_SECONDS = 86_400;
/** The longest time the server accepts: 100 years of 365 days. */
export const MAX_TTL_SECONDS = 36_500 * DAY_SECONDS;

/** Days in whole seconds; null when it isn't a time the server accepts. Fractions keep a TTL set elsewhere exact. */
export function daysToSeconds(days: number | null): number | null {
  const seconds = days === null ? NaN : Math.round(days * DAY_SECONDS);
  return seconds >= 1 && seconds <= MAX_TTL_SECONDS ? seconds : null;
}

export const secondsToDays = (seconds: number): number => seconds / DAY_SECONDS;

/** How long files are kept, in a few words. */
export function retentionLabel(p: { mode: AttachmentRetentionMode; ttlSeconds?: number }): string {
  if (p.mode === 'disabled') return 'Forever';
  if (p.mode !== 'ttl' || !p.ttlSeconds) return 'Unknown';
  const days = Number((p.ttlSeconds / DAY_SECONDS).toFixed(2));
  const [n, unit] = days > 0 && days % 365 === 0 ? [days / 365, 'year'] : [days, 'day'];
  return `${n.toLocaleString()} ${unit}${n === 1 ? '' : 's'}`;
}

export const STALE_PREVIEW = 'The files have changed. Check the number and try again.';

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
