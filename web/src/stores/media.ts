// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import { SharkfinError, type MediaConfig, type SharkfinClient } from '@workfort/sharkfin-client';

/** Most files in one message when the server doesn't say: its own limit, domain.MaxAttachmentsPerMessage. */
const DEFAULT_MAX_ATTACHMENTS = 10;

/** Waits before asking again while the settings have never loaded. After the last one, the next refresh() starts over. */
const RETRY_DELAYS_MS = [1_000, 2_000, 4_000, 8_000, 15_000, 30_000];

/** The server has no media settings: it is older than they are. Any other failure says nothing about uploads. */
const isUnsupported = (err: unknown) => err instanceof SharkfinError && (err.status === 404 || err.status === 501);

/**
 * Server media settings, loaded at once and again on refresh(), which the app calls on reconnect and when the
 * person comes back. Uploads are off until they load, and on servers without them. A passing failure keeps the
 * settings already loaded.
 */
export function createMediaStore(client: SharkfinClient, can: (permission: string) => boolean) {
  const [config, setConfig] = createSignal<MediaConfig | null>(null);
  let generation = 0;
  let retryTimer: ReturnType<typeof setTimeout> | undefined;

  async function load(attempt: number): Promise<void> {
    const gen = ++generation;
    clearTimeout(retryTimer);
    try {
      const next = (await client.mediaConfig()) ?? null;
      if (gen === generation) setConfig(next);
    } catch (err) {
      if (gen !== generation) return;
      if (isUnsupported(err)) setConfig(null);
      else if (config() === null && attempt < RETRY_DELAYS_MS.length) {
        retryTimer = setTimeout(() => void load(attempt + 1), RETRY_DELAYS_MS[attempt]);
      }
    }
  }

  /** Asks the server again. Never rejects. */
  const refresh = (): Promise<void> => load(0);

  onCleanup(() => {
    generation++;
    clearTimeout(retryTimer);
  });
  void refresh();

  const enabled = () => config()?.enabled === true;
  const hasPermission = () => can('upload_media');

  return {
    config,
    refresh,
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
