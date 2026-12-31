// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import type { MediaConfig, SharkfinClient } from '@workfort/sharkfin-client';

/** Most files in one message when the server doesn't say: its own limit, domain.MaxAttachmentsPerMessage. */
const DEFAULT_MAX_ATTACHMENTS = 10;

/**
 * Server media settings, loaded once per connection. Until they load, and when
 * they can't be (older servers have no such endpoint), uploads are off.
 */
export function createMediaStore(client: SharkfinClient, can: (permission: string) => boolean) {
  const [config, setConfig] = createSignal<MediaConfig | null>(null);
  let generation = 0;

  async function load(): Promise<void> {
    const gen = ++generation;
    let next: MediaConfig | null = null;
    try {
      next = (await client.mediaConfig()) ?? null;
    } catch {
      // Uploads stay off.
    }
    if (gen === generation) setConfig(next);
  }

  const onReconnect = () => void load();
  client.on?.('reconnect', onReconnect);
  onCleanup(() => {
    generation++;
    client.off?.('reconnect', onReconnect);
  });
  void load();

  const enabled = () => config()?.enabled === true;
  const hasPermission = () => can('upload_media');

  return {
    config,
    /** Whether the server accepts media. */
    enabled,
    /** Whether the user has the `upload_media` permission. */
    hasPermission,
    /** Whether to offer uploads at all. */
    canUpload: () => enabled() && hasPermission(),
    /** Largest file in bytes; undefined when the server didn't say. */
    maxUploadBytes: () => config()?.maxUploadBytes,
    /** Most files the server takes in one message. */
    maxAttachments: () => config()?.maxAttachments ?? DEFAULT_MAX_ATTACHMENTS,
  };
}

export type MediaStore = ReturnType<typeof createMediaStore>;
