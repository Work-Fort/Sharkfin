// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import type { Attachment, AttachmentShare, SharkfinClient } from '@workfort/sharkfin-client';

/** How long what is known about a file's public link is good enough to decide whether to offer it. */
const LOOK_AGAIN_MS = 60_000;

/** Whether a link still works. */
function isActive(share: AttachmentShare | undefined): boolean {
  return !!share?.link && Date.parse(share.link.expiresAt) > Date.now();
}

/**
 * The public links of attachments, and the file whose dialog is open. History doesn't say which files have a link or
 * who may make one (it depends on the channel), so that is looked up when a reader turns to a message's files.
 */
export function createAttachmentShares(client: SharkfinClient, can: (permission: string) => boolean) {
  const [known, setKnown] = createSignal<Record<string, AttachmentShare>>({});
  const [target, setTarget] = createSignal<Attachment | null>(null);
  const looked = new Map<string, number>();

  function remember(id: string, share: AttachmentShare): AttachmentShare {
    looked.set(id, Date.now());
    setKnown((prev) => ({ ...prev, [id]: share }));
    return share;
  }
  async function load(id: string): Promise<AttachmentShare> {
    return remember(id, await client.getAttachmentShare(id));
  }

  return {
    /** The file whose dialog is open. */
    target,
    open: (attachment: Attachment) => setTarget(attachment),
    close: () => setTarget(null),
    /** Whether to show the action: to those who may make a link, and to everyone once there is one to copy. */
    offered(id: string): boolean {
      const share = known()[id];
      return share ? share.canShare || isActive(share) : can('share_media');
    },
    /** Looks the files up unless that was done just now. Never rejects. */
    look(ids: string[]): void {
      const now = Date.now();
      for (const id of ids) {
        if (now - (looked.get(id) ?? -Infinity) < LOOK_AGAIN_MS) continue;
        looked.set(id, now);
        // An older server, or media turned off: nothing to offer.
        load(id).catch(() => {});
      }
    },
    load,
    /** Makes a link. `created` is false when someone else's active link was there first. */
    async create(id: string, ttlSeconds: number, replace: boolean): Promise<{ created: boolean; share: AttachmentShare }> {
      const { created, link } = await client.createAttachmentShare(id, { ttlSeconds, replace });
      return { created, share: remember(id, { canShare: true, link }) };
    },
    async revoke(id: string): Promise<AttachmentShare> {
      await client.revokeAttachmentShare(id);
      return remember(id, { canShare: true, link: null });
    },
  };
}

export type AttachmentShares = ReturnType<typeof createAttachmentShares>;
