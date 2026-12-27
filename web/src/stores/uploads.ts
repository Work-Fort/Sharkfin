// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import { SharkfinError, type Attachment, type ChannelRenamed, type SharkfinClient } from '@workfort/sharkfin-client';
import { formatFileTimestamp } from '../lib/date';
import { setQueuedFiles } from '../lib/rollout';
import { needsProbe, probeMedia } from '../lib/media-probe';
import { modelPoster } from '../lib/model-poster';
import { modelFormat } from '../lib/models';
import type { MediaStore } from './media';
import type { CustomSend } from '../lib/custom-media';
import type { SendMessageOptions } from './messages';

const MAX_CONCURRENT = 3;

/** `uploading` includes files still waiting for a free slot, at 0%. */
export type UploadState = 'uploading' | 'ready' | 'failed';

/**
 * A file in a channel's queue. The object stays the same for the file's whole
 * life; its functions are reactive.
 */
export interface UploadItem {
  readonly id: string;
  readonly file: File;
  /** Name it is uploaded under. */
  readonly name: string;
  /** Object URL for images (never SVG), and for a 3D model once its picture is drawn. Revoked once the item leaves the queue. */
  readonly previewUrl?: string;
  state: () => UploadState;
  /** Whole percentage of bytes sent, 0-100. Still `uploading` at 100 while the server stores the file. */
  progress: () => number;
  /** Readable reason, set when failed. */
  error: () => string | undefined;
  /** Server record, set when ready. */
  attachment: () => Attachment | undefined;
  /** In a message being sent now, so it can't be removed. */
  sending: () => boolean;
}

/** A file that never entered the queue, with the reason to show. */
export interface RejectedFile {
  file: File;
  message: string;
}

/** Thrown by send() when nothing was sent because of the queue. The message is fit to show. */
export class SendBlockedError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'SendBlockedError';
  }
}

interface Entry extends UploadItem {
  /** Follows renames. */
  channel: string;
  removed: boolean;
  /** Plain copy of previewUrl, to revoke. */
  objectUrl?: string;
  setPreview: (picture: Blob) => void;
  /** Plain copy of sending(), which lags its write until the next flush. */
  sendingNow: boolean;
  abort?: AbortController;
  setState: (s: UploadState) => void;
  setProgress: (n: number) => void;
  setError: (e: string | undefined) => void;
  setAttachment: (a: Attachment | undefined) => void;
  setSending: (s: boolean) => void;
}

const DISABLED_MESSAGE = 'File uploads are turned off on this server.';
const FORBIDDEN_MESSAGE = "You don't have permission to upload files here.";

function formatLimit(bytes: number): string {
  const units = ['bytes', 'KB', 'MB', 'GB'];
  let n = bytes;
  let unit = 0;
  while (n >= 1024 && unit < units.length - 1) {
    n /= 1024;
    unit++;
  }
  return `${Math.floor(n * 10) / 10} ${units[unit]}`;
}

export function tooLargeMessage(limit: number | undefined): string {
  return limit ? `This file is too large. The limit is ${formatLimit(limit)}.` : 'This file is too large.';
}

function tooManyMessage(limit: number | undefined): string {
  return limit === 1 ? 'You can attach one file per message.' : `You can attach up to ${limit} files to a message.`;
}

function rateLimitMessage(waitMs: number): string {
  const seconds = Math.ceil(waitMs / 1000);
  if (seconds <= 0) return 'Too many uploads. Try again in a moment.';
  const [n, unit] = seconds < 60 ? [seconds, 'second'] : [Math.ceil(seconds / 60), 'minute'];
  return `Too many uploads. Try again in ${n} ${unit}${n === 1 ? '' : 's'}.`;
}

function isPreviewable(file: File): boolean {
  return /^image\/(?!svg)/i.test(file.type) && typeof URL.createObjectURL === 'function';
}

interface UploadStoreOptions {
  media: Pick<MediaStore, 'enabled' | 'hasPermission' | 'maxUploadBytes' | 'maxAttachments'>;
  sendMessage: (body: string, opts: SendMessageOptions) => Promise<unknown>;
}

/** Files waiting to be sent, per channel. Kept in memory only. */
export function createUploadStore(client: SharkfinClient, opts: UploadStoreOptions) {
  const { media } = opts;
  const [queues, setQueues] = createSignal<ReadonlyMap<string, readonly Entry[]>>(new Map());
  const waiting: Entry[] = [];
  let running = 0;
  let nextId = 0;
  // The server's rate limit covers the user, not one file or channel.
  let rateLimitedUntil = 0;
  let disposed = false;

  /** Skips removed entries: queues() lags their removal until the next flush. */
  const entries = (channel: string): readonly Entry[] =>
    (queues().get(channel) ?? []).filter((e) => !e.removed);
  /** Tracks sending() but answers from the plain copy, so a second send in the same tick sees the first. */
  const isSending = (e: Entry): boolean => {
    e.sending();
    return e.sendingNow;
  };
  /** Files that will go with the next message: not those in one already being sent. */
  const unsent = (channel: string) => entries(channel).filter((e) => !isSending(e));

  function updateQueue(channel: string, update: (prev: readonly Entry[]) => readonly Entry[]): void {
    // Reads lag writes until the next flush, so count the queue being written.
    let queued = 0;
    setQueues((prev) => {
      const next = new Map(prev);
      const list = update(prev.get(channel) ?? []);
      if (list.length > 0) next.set(channel, list);
      else next.delete(channel);
      queued = [...next.values()].flat().length;
      return next;
    });
    setQueuedFiles(queued);
  }

  function uniqueName(file: File, alsoTaken: readonly Entry[]): string {
    if (file.name.toLowerCase() !== 'image.png') return file.name;
    // Entries added in this call are not readable from queues() until the next flush.
    const taken = new Set([...[...queues().values()].flat(), ...alsoTaken].map((e) => e.name));
    const base = `image-${formatFileTimestamp(new Date())}`;
    let name = `${base}.png`;
    for (let n = 2; taken.has(name); n++) name = `${base}-${n}.png`;
    return name;
  }

  function createEntry(channel: string, file: File, alsoTaken: readonly Entry[]): Entry {
    const [state, setState] = createSignal<UploadState>('uploading');
    const [progress, setProgress] = createSignal(0);
    const [error, setError] = createSignal<string | undefined>();
    const [attachment, setAttachment] = createSignal<Attachment | undefined>();
    const [sending, setSending] = createSignal(false);
    const objectUrl = isPreviewable(file) ? URL.createObjectURL(file) : undefined;
    const [previewUrl, setPreviewUrl] = createSignal(objectUrl);
    return {
      id: `upload-${++nextId}`,
      channel,
      file,
      name: uniqueName(file, alsoTaken),
      get previewUrl() {
        return previewUrl();
      },
      objectUrl,
      setPreview(picture) {
        if (this.removed) return;
        this.objectUrl = URL.createObjectURL(picture);
        setPreviewUrl(this.objectUrl);
      },
      removed: false,
      sendingNow: false,
      state, setState, progress, setProgress, error, setError, attachment, setAttachment, sending, setSending,
    };
  }

  function fail(entry: Entry, message: string): void {
    entry.setError(message);
    entry.setState('failed');
  }

  function failureMessage(err: unknown): string {
    if (err instanceof SharkfinError && err.status != null) {
      switch (err.status) {
        case 403:
          return FORBIDDEN_MESSAGE;
        case 413:
          return tooLargeMessage(media.maxUploadBytes());
        case 429: {
          const waitMs = (err.retryAfter ?? 0) * 1000;
          rateLimitedUntil = Math.max(rateLimitedUntil, Date.now() + waitMs);
          return rateLimitMessage(waitMs);
        }
        case 503:
          if (/disabled/i.test(err.serverMessage)) return DISABLED_MESSAGE;
          break;
        case 408:
        case 504:
          return 'The upload took too long. Try again.';
      }
      return 'The server could not accept this file. Try again.';
    }
    if (err instanceof TypeError) return 'Upload failed. Check your connection and try again.';
    return 'Upload failed. Try again.';
  }

  function deletePending(entry: Entry, attachmentId: string): void {
    // Best effort: the server cleans up unsent uploads itself after a while.
    client.deletePendingAttachment(entry.channel, attachmentId).catch(() => {});
  }

  async function upload(entry: Entry): Promise<void> {
    const abort = new AbortController();
    entry.abort = abort;
    // Drawn while the file is sent.
    const poster = modelPoster(entry.file, entry.name, abort.signal).then((picture) => {
      if (picture) entry.setPreview(picture);
      return picture;
    });
    try {
      // The server can't read the size of every format, and messages need it to reserve space.
      const size = needsProbe(entry.file) ? await probeMedia(entry.file) : undefined;
      if (entry.removed) return;
      const attachment = await client.uploadAttachment(entry.channel, entry.file, {
        ...size,
        filename: entry.name,
        signal: abort.signal,
        onProgress: ({ loaded, total }) => {
          if (total > 0) entry.setProgress(Math.min(100, Math.floor((loaded / total) * 100)));
        },
      });
      if (entry.removed) {
        // Finished before the abort reached it.
        deletePending(entry, attachment.id);
        return;
      }
      // Known from here on, so that removing the file deletes it from the server.
      entry.setAttachment(attachment);
      entry.setProgress(100);
      if (attachment.contentType && modelFormat(attachment)) {
        const picture = await poster;
        // A model without its picture is still worth sending.
        if (picture && !entry.removed) {
          await client.setAttachmentPoster(entry.channel, attachment.id, picture, { signal: abort.signal }).catch(() => {});
        }
        if (entry.removed) return;
      }
      entry.setState('ready');
    } catch (err) {
      if (!entry.removed) fail(entry, failureMessage(err));
    } finally {
      entry.abort = undefined;
    }
  }

  function startWaiting(): void {
    while (running < MAX_CONCURRENT && waiting.length > 0) {
      const entry = waiting.shift()!;
      const waitMs = rateLimitedUntil - Date.now();
      if (waitMs > 0) {
        // Fail with the time left rather than send a request the server asked us not to.
        fail(entry, rateLimitMessage(waitMs));
        continue;
      }
      running++;
      void upload(entry).finally(() => {
        running--;
        startWaiting();
      });
    }
  }

  /** Stops an entry's upload and frees what it holds. */
  function release(entry: Entry): void {
    entry.removed = true;
    const i = waiting.indexOf(entry);
    if (i !== -1) waiting.splice(i, 1);
    entry.abort?.abort();
    if (entry.objectUrl) URL.revokeObjectURL(entry.objectUrl);
  }

  /** Takes entries out of the queue and frees what they hold. */
  function drop(channel: string, gone: readonly Entry[]): void {
    for (const entry of gone) release(entry);
    updateQueue(channel, (prev) => prev.filter((e) => !gone.includes(e)));
  }

  /**
   * Queues files and starts uploading. Files that can't be sent (too large, too
   * many, uploads off) are returned with a reason and don't enter the queue.
   */
  function add(channel: string, files: Iterable<File>): { added: UploadItem[]; rejected: RejectedFile[] } {
    const added: Entry[] = [];
    const rejected: RejectedFile[] = [];
    if (disposed || !channel) return { added, rejected };
    const maxBytes = media.maxUploadBytes();
    const maxFiles = media.maxAttachments();
    let count = unsent(channel).length;
    for (const file of files) {
      let message: string | undefined;
      if (!media.enabled()) message = DISABLED_MESSAGE;
      else if (!media.hasPermission()) message = FORBIDDEN_MESSAGE;
      else if (file.size === 0) message = 'This file is empty.';
      else if (maxBytes != null && file.size > maxBytes) message = tooLargeMessage(maxBytes);
      else if (maxFiles != null && count >= maxFiles) {
        message = tooManyMessage(maxFiles);
      }
      if (message) {
        rejected.push({ file, message });
        continue;
      }
      const entry = createEntry(channel, file, added);
      added.push(entry);
      waiting.push(entry);
      updateQueue(channel, (prev) => [...prev, entry]);
      count++;
    }
    startWaiting();
    return { added, rejected };
  }

  /** Removes a file, stopping its upload or deleting it from the server. Ignored while it is being sent. */
  function remove(channel: string, id: string): void {
    const entry = entries(channel).find((e) => e.id === id);
    if (entry) removeAll(channel, [entry]);
  }

  /** Removes all of a channel's files, except any being sent. */
  function clear(channel: string): void {
    removeAll(channel, entries(channel));
  }

  function removeAll(channel: string, list: readonly Entry[]): void {
    const gone = list.filter((e) => !isSending(e));
    if (gone.length === 0) return;
    drop(channel, gone);
    for (const entry of gone) {
      const attachment = entry.attachment();
      if (attachment) deletePending(entry, attachment.id);
    }
  }

  /** Uploads a failed file again. */
  function retry(channel: string, id: string): void {
    const entry = entries(channel).find((e) => e.id === id);
    if (!entry || entry.state() !== 'failed') return;
    entry.setError(undefined);
    entry.setProgress(0);
    entry.setState('uploading');
    waiting.push(entry);
    startWaiting();
  }

  /** Why the channel's files prevent sending, or undefined if they don't. */
  function sendBlocker(channel: string): string | undefined {
    const list = unsent(channel);
    if (list.some((e) => e.state() === 'failed')) return 'Remove or retry the files that failed to upload.';
    if (list.some((e) => e.state() === 'uploading')) return 'Wait for your files to finish uploading.';
    const max = media.maxAttachments();
    if (max != null && list.length > max) return `Remove some files. ${tooManyMessage(max)}`;
    return undefined;
  }

  /** Whether send() would go ahead with this text. */
  function canSend(channel: string, body: string): boolean {
    return Boolean(channel) && !sendBlocker(channel) && (body.trim() !== '' || unsent(channel).length > 0);
  }

  /**
   * Sends text with the channel's files. The files leave the queue only once the
   * message is sent; on failure this rejects and they stay. Files added meanwhile
   * belong to the next message.
   */
  async function send(channel: string, body: string, custom?: CustomSend): Promise<void> {
    const blocker = sendBlocker(channel);
    if (blocker) throw new SendBlockedError(blocker);
    const files = unsent(channel);
    const setSending = (value: boolean) =>
      files.forEach((e) => {
        e.sendingNow = value;
        e.setSending(value);
      });
    setSending(true);
    try {
      await opts.sendMessage(body, { channel, attachmentIds: files.map((e) => e.attachment()!.id), ...custom });
    } catch (err) {
      setSending(false);
      throw err;
    }
    // After a rename mid-send the files are under the new name.
    if (files.length > 0 && !disposed) drop(files[0]!.channel, files);
  }

  const onRenamed = (raw: unknown) => {
    const { oldName, newName } = raw as ChannelRenamed;
    const moved = entries(oldName);
    if (moved.length === 0 || oldName === newName) return;
    for (const entry of moved) entry.channel = newName;
    updateQueue(oldName, () => []);
    updateQueue(newName, (prev) => [...prev, ...moved]);
  };
  client.on?.('channel.renamed', onRenamed);

  onCleanup(() => {
    client.off?.('channel.renamed', onRenamed);
    disposed = true;
    // Solid 2 forbids writing signals during cleanup; the store is going away, so
    // only free what the entries hold and report the queue as empty.
    for (const list of queues().values()) list.forEach(release);
    setQueuedFiles(0);
  });

  return {
    /** The channel's files, in order. */
    items: (channel: string): readonly UploadItem[] => entries(channel),
    add,
    remove,
    retry,
    clear,
    sendBlocker,
    canSend,
    send,
  };
}

export type UploadStore = ReturnType<typeof createUploadStore>;
