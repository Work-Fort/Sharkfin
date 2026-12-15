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
  return a.length === b.length && a.every((att, i) => att.id === b[i]!.id && (!isLinkExpired(att) || !b[i]!.url));
}

/** Applies fresh links. Messages that don't change, and an unchanged list, are returned as they were. */
export function withAttachmentUrls<T extends Message>(messages: T[], urls: AttachmentUrls): T[] {
  const changed = (a: Attachment) => {
    const next = Object.hasOwn(urls, a.id) ? urls[a.id] : undefined;
    return next && (next.url !== a.url || next.urlExpiresAt !== a.urlExpiresAt) ? next : undefined;
  };
  if (!messages.some((m) => m.attachments?.some(changed))) return messages;
  return messages.map((m) =>
    m.attachments?.some(changed)
      ? { ...m, attachments: m.attachments.map((a) => ({ ...a, ...changed(a) })) }
      : m,
  );
}
