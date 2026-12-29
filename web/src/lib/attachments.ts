// SPDX-License-Identifier: Apache-2.0
import type { Attachment, AttachmentUrl, Message } from '@workfort/sharkfin-client';

/** Signed links keyed by attachment ID. */
export type AttachmentUrls = Record<string, AttachmentUrl>;

/** Refresh a little early so a link doesn't expire while the browser is using it. */
const EXPIRY_MARGIN_MS = 30_000;

/** Whether an attachment has no link, or one that has expired or is about to. */
export function isLinkExpired(a: Pick<Attachment, 'url' | 'urlExpiresAt'>, now: number = Date.now()): boolean {
  if (!a.url) return true;
  const expires = a.urlExpiresAt ? Date.parse(a.urlExpiresAt) : NaN;
  return !Number.isNaN(expires) && expires - EXPIRY_MARGIN_MS <= now;
}

/**
 * Whether freshly fetched attachments can be ignored in favour of the current
 * ones. Every fetch signs new links, so a link only counts as a difference once
 * the current one has expired; otherwise each refresh would reload all media.
 */
export function sameAttachments(current?: Attachment[], fetched?: Attachment[]): boolean {
  const a = current ?? [];
  const b = fetched ?? [];
  return a.length === b.length && a.every((att, i) => att.id === b[i]!.id && !att.removal === !b[i]!.removal && (!isLinkExpired(att) || !b[i]!.url));
}

/** Applies fresh links. Attachments and messages that don't change, and an unchanged list, are returned as they were. */
export function withAttachmentUrls<T extends Message>(messages: T[], urls: AttachmentUrls): T[] {
  const changed = (a: Attachment) => {
    const next = !a.removal && Object.hasOwn(urls, a.id) ? urls[a.id] : undefined;
    return next && (next.url !== a.url || next.urlExpiresAt !== a.urlExpiresAt) ? next : undefined;
  };
  if (!messages.some((m) => m.attachments?.some(changed))) return messages;
  // An unchanged attachment stays the same object, so what shows it doesn't update.
  const update = (a: Attachment): Attachment => {
    const next = changed(a);
    return next ? { ...a, ...next } : a;
  };
  return messages.map((m) => (m.attachments?.some(changed) ? { ...m, attachments: m.attachments.map(update) } : m));
}

/** Shown in place of a file that a cleanup removed. */
export const REMOVED_TEXT = '[attachment removed]';

/** Stands in for the text of a message that only has files, where the files can't be shown. */
export function attachmentSummary(attachments: Attachment[] | undefined): string {
  const [first, ...rest] = attachments ?? [];
  if (!first) return '';
  const name = first.removal ? REMOVED_TEXT : first.filename;
  return rest.length === 0 ? name : `${name} and ${rest.length} more file${rest.length === 1 ? '' : 's'}`;
}

/** How an attachment is shown in a message. Only types the server allows inline are ever rendered. */
export type AttachmentKind = 'image' | 'video' | 'audio' | 'file';

export function attachmentKind(a: Pick<Attachment, 'contentType' | 'inline'>): AttachmentKind {
  if (!a.inline || /^image\/svg/i.test(a.contentType)) return 'file';
  const family = /^(image|video|audio)\//i.exec(a.contentType)?.[1];
  return (family?.toLowerCase() as AttachmentKind | undefined) ?? 'file';
}

/** The largest Ogg file that is downloaded ahead to get its length right. */
const OGG_PRELOAD_MAX_BYTES = 5 * 1024 * 1024;

/**
 * Whether the whole file has to load before its length can be trusted. With
 * preload="metadata" WebKitGTK gives Ogg files a length before it has read the end.
 */
export function needsFullPreload(a: Pick<Attachment, 'contentType' | 'sizeBytes'>): boolean {
  return /^audio\/(ogg|opus)\b/i.test(a.contentType) && a.sizeBytes <= OGG_PRELOAD_MAX_BYTES;
}
