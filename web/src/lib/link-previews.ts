// SPDX-License-Identifier: Apache-2.0
// The state of a message's link previews, which only ever goes one way: pending, then settled, then perhaps removed by
// the author. Events and pages of history can come in any order, so an older state never replaces a later one.
import type { LinkPreview } from '@workfort/sharkfin-client';

interface PreviewFields {
  linkPreviews?: LinkPreview[];
  linkPreviewsPending?: boolean;
  linkPreviewsRemoved?: boolean;
}

/** Only the fields that say something, to copy from a live message. */
export function linkPreviewFields(m: PreviewFields): PreviewFields {
  return {
    ...(m.linkPreviews?.length ? { linkPreviews: m.linkPreviews } : {}),
    ...(m.linkPreviewsPending ? { linkPreviewsPending: true } : {}),
    ...(m.linkPreviewsRemoved ? { linkPreviewsRemoved: true } : {}),
  };
}

const KEYS = [
  'url', 'siteName', 'title', 'description', 'themeColor', 'cardType', 'imageUrl', 'imageWidth', 'imageHeight', 'imageAlt', 'iconUrl',
] as const satisfies readonly (keyof LinkPreview)[];

export function samePreviews(a: readonly LinkPreview[] = [], b: readonly LinkPreview[] = []): boolean {
  return a === b || (a.length === b.length && a.every((p, i) => KEYS.every((k) => p[k] === b[i]![k])));
}

export function sameLinkPreviews(a: PreviewFields, b: PreviewFields): boolean {
  return (
    Boolean(a.linkPreviewsPending) === Boolean(b.linkPreviewsPending) &&
    Boolean(a.linkPreviewsRemoved) === Boolean(b.linkPreviewsRemoved) &&
    samePreviews(a.linkPreviews, b.linkPreviews)
  );
}

/** Whether the author can still take the previews of the message away. */
export function hasLinkPreviews(m: PreviewFields): boolean {
  return !m.linkPreviewsRemoved && Boolean(m.linkPreviewsPending || m.linkPreviews?.length);
}

const REMOVED: PreviewFields = { linkPreviewsRemoved: true };
/** Updates kept for messages that are still on their way in a page of history. */
const MAX_KEPT = 500;

/** Remembers the last update of each message, and puts it into lists that were read before it. */
export function createLinkPreviewUpdates() {
  const latest = new Map<number, PreviewFields>();

  function replace<M extends { id?: number } & PreviewFields>(list: M[], stateOf: (m: M) => PreviewFields | undefined): M[] {
    let next: M[] | undefined;
    list.forEach((m, i) => {
      const state = stateOf(m);
      if (!state || sameLinkPreviews(m, state)) return;
      const { linkPreviews: _previews, linkPreviewsPending: _pending, linkPreviewsRemoved: _removed, ...rest } = m;
      (next ??= list.slice())[i] = { ...rest, ...state } as M;
    });
    return next ?? list;
  }

  return {
    /** Takes an update in. Once removed, previews never come back. */
    note(messageId: number, update: PreviewFields): void {
      if (latest.get(messageId)?.linkPreviewsRemoved) return;
      latest.delete(messageId);
      latest.set(messageId, update.linkPreviewsRemoved ? REMOVED : linkPreviewFields(update));
      if (latest.size > MAX_KEPT) latest.delete(latest.keys().next().value!);
    },
    /** The list with the last update of this message, for when it has just come. */
    update<M extends { id?: number } & PreviewFields>(list: M[], messageId: number): M[] {
      return replace(list, (m) => (m.id === messageId && !m.linkPreviewsRemoved ? latest.get(messageId) : undefined));
    },
    /** The list with the updates that its messages were read too early for. */
    catchUp<M extends { id?: number } & PreviewFields>(list: M[]): M[] {
      if (latest.size === 0) return list;
      return replace(list, (m) => {
        const state = m.id == null ? undefined : latest.get(m.id);
        return state && !m.linkPreviewsRemoved && (state.linkPreviewsRemoved || m.linkPreviewsPending) ? state : undefined;
      });
    },
  };
}
