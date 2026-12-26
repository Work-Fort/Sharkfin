// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { Attachment, AttachmentShare, ShareConfig, SharkfinClient } from '@workfort/sharkfin-client';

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
  /** Null until the server said, and with older servers, which don't. */
  const [config, setConfig] = createSignal<ShareConfig | null>(null);
  const [known, setKnown] = createSignal<Record<string, AttachmentShare>>({});
  const [target, setTarget] = createSignal<Attachment | null>(null);
  const looked = new Map<string, number>();
  let refreshed = 0;
  let generation = 0;

  /** Asks whether public links are configured. Keeps what is known when that fails. */
  async function refresh(): Promise<void> {
    refreshed = Date.now();
    const gen = ++generation;
    try {
      const next = await client.shareConfig();
      if (gen === generation) setConfig(next);
    } catch {
      // Nothing new.
    }
  }
  /** Asks again while links are not known to be configured. */
  function recheck(): void {
    if (!config()?.configured) void refresh();
  }
  const onReconnect = () => void refresh();
  client.on?.('reconnect', onReconnect);
  onCleanup(() => {
    generation++;
    client.off?.('reconnect', onReconnect);
  });
  void refresh();

  const canConfigure = () => config()?.canConfigure === true;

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
    open(attachment: Attachment): void {
      setTarget(attachment);
      recheck();
    },
    close: () => setTarget(null),
    /** The server has no public address for links: none can be made or copied. */
    unconfigured: () => config()?.configured === false,
    canConfigure,
    /** Call after the public address may have changed. */
    refresh,
    /**
     * Whether to show the action: to those who may make a link, and to everyone once there is one to copy. While links
     * have no public address, only to those who can set one, and to those who can revoke a link made earlier.
     */
    offered(id: string): boolean {
      const share = known()[id];
      const mayShare = share ? share.canShare : can('share_media');
      if (config()?.configured) return mayShare || (isActive(share) && !!share?.link?.url);
      return mayShare && (canConfigure() || isActive(share));
    },
    /** Looks the files up unless that was done just now. Never rejects. */
    look(ids: string[]): void {
      const now = Date.now();
      if (now - refreshed >= LOOK_AGAIN_MS) recheck();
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
      try {
        const { created, link } = await client.createAttachmentShare(id, { ttlSeconds, replace });
        return { created, share: remember(id, { canShare: true, link }) };
      } catch (err) {
        // The public address may have been cleared meanwhile.
        if ((err as { status?: number })?.status === 503) await refresh();
        throw err;
      }
    },
    async revoke(id: string): Promise<AttachmentShare> {
      await client.revokeAttachmentShare(id);
      return remember(id, { canShare: true, link: null });
    },
  };
}

export type AttachmentShares = ReturnType<typeof createAttachmentShares>;
