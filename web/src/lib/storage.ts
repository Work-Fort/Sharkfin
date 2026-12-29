// SPDX-License-Identifier: Apache-2.0
import {
  attachmentStorageErrorCode,
  type AttachmentMediaKind,
  type AttachmentPruneFilter,
  type AttachmentRetentionMode,
  type AttachmentRetentionPolicy,
} from '@workfort/sharkfin-client';
import { formatFullTimestamp } from './date';
import { changeFailure } from './mention-names';
import { formatBytes } from './models';

export const MEDIA_KINDS: readonly { kind: AttachmentMediaKind; label: string }[] = [
  { kind: 'image', label: 'Images' },
  { kind: 'video', label: 'Videos' },
  { kind: 'audio', label: 'Audio' },
  { kind: 'document', label: 'Documents' },
  { kind: 'archive', label: 'Archives and apps' },
  { kind: 'other', label: 'Other files' },
];

export const kindLabel = (kind: AttachmentMediaKind): string => MEDIA_KINDS.find((k) => k.kind === kind)?.label ?? 'Other files';

export const fileCount = (n: number): string => `${n.toLocaleString()} ${n === 1 ? 'attachment' : 'attachments'}`;

/** The conditions of a filter, as the server understood them. */
export function describeFilter(f: AttachmentPruneFilter): string[] {
  return [
    ...(f.olderThan ? [`Attached before ${formatFullTimestamp(f.olderThan)}`] : []),
    ...(f.minSizeBytes ? [`${formatBytes(f.minSizeBytes)} or larger`] : []),
    ...(f.mediaKinds?.length ? [f.mediaKinds.map(kindLabel).join(', ')] : []),
  ];
}

/** The longest time the server accepts: 100 years of 365 days. */
export const MAX_TTL_SECONDS = 3_153_600_000;

const UNITS = [
  { unit: 'days', seconds: 86_400 },
  { unit: 'hours', seconds: 3_600 },
  { unit: 'minutes', seconds: 60 },
  { unit: 'seconds', seconds: 1 },
] as const;
export type TtlUnit = (typeof UNITS)[number]['unit'];
export const TTL_UNITS: readonly TtlUnit[] = UNITS.map((u) => u.unit);

/** A TTL in the largest unit that keeps it exact. */
export function splitTtl(seconds: number): { amount: number; unit: TtlUnit } {
  const u = UNITS.find((x) => seconds % x.seconds === 0) ?? UNITS[3];
  return { amount: seconds / u.seconds, unit: u.unit };
}

/** The TTL in seconds, or null when it isn't one the server accepts. */
export function joinTtl(amount: string, unit: TtlUnit): number | null {
  if (!/^\d+$/.test(amount.trim())) return null;
  const seconds = Number(amount) * UNITS.find((u) => u.unit === unit)!.seconds;
  return seconds >= 1 && seconds <= MAX_TTL_SECONDS ? seconds : null;
}

export function describeTtl(seconds: number): string {
  const { amount, unit } = splitTtl(seconds);
  return `${amount.toLocaleString()} ${amount === 1 ? unit.slice(0, -1) : unit}`;
}

/** What a mode does, in a sentence. */
export function describeRetention(p: { mode: AttachmentRetentionMode; ttlSeconds?: number }): string {
  switch (p.mode) {
    case 'ttl':
      return p.ttlSeconds ? `Attachments are removed after ${describeTtl(p.ttlSeconds)}.` : 'Attachments are removed after a time.';
    case 'disabled':
      return 'Nothing is removed automatically.';
    case 'inherit':
      return "The server's policy applies.";
    default:
      return 'Unknown policy: this version of Chat does not know it.';
  }
}

/** Whether a channel that inherits `fort` has attachments removed, as far as this version can tell. */
export const removes = (p: Pick<AttachmentRetentionPolicy, 'mode'> | undefined): boolean => p?.mode === 'ttl' || p?.mode === 'unspecified';

/** Why a storage call failed, for people. */
export function storageFailure(err: unknown, what: string): string {
  switch (attachmentStorageErrorCode(err)) {
    case 'PERMISSION_DENIED':
      return `${what} You don't have permission.`;
    case 'NOT_FOUND':
      return `${what} The channel doesn't exist, or you can't read it.`;
    case 'PREVIEW_STALE':
      return 'Nothing was removed: something changed since the preview, or it expired. Preview again to see what would be removed now.';
    case 'IDEMPOTENCY_CONFLICT':
      return 'Nothing was removed: this request was used for another preview. Preview again.';
    case 'REVISION_CONFLICT':
      return 'Nothing was saved: the policy changed since you opened it. This is the current one. Check it and save again.';
    case undefined:
      return changeFailure(err, what);
    default: {
      const message = (err as { body?: { message?: unknown } }).body?.message;
      return typeof message === 'string' && message ? `${what} ${message}` : what;
    }
  }
}
