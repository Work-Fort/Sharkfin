// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import { SharkfinError, type Attachment, type UploadOptions } from '@workfort/sharkfin-client';
import { createUploadStore, SendBlockedError } from '../../src/stores/uploads';
import { isUnsafeToReload, setQueuedFiles } from '../../src/lib/rollout';
import { createMessageStore } from '../../src/stores/messages';
import { createMockClient, flushPromises } from '../helpers';

const { modelPoster } = vi.hoisted(() => ({ modelPoster: vi.fn() }));
vi.mock('../../src/lib/model-poster', () => ({ modelPoster }));

interface Call {
  channel: string;
  file: File;
  opts: UploadOptions;
  resolve: (id: string, over?: Partial<Attachment>) => Promise<void>;
  reject: (err: unknown) => Promise<void>;
}

let createURL: ReturnType<typeof vi.fn>;
let revokeURL: ReturnType<typeof vi.fn>;

beforeEach(() => {
  modelPoster.mockReset().mockResolvedValue(null);
  let n = 0;
  createURL = vi.fn(() => `blob:${++n}`);
  revokeURL = vi.fn();
  Object.assign(URL, { createObjectURL: createURL, revokeObjectURL: revokeURL });
});
afterEach(() => {
  vi.useRealTimers();
});

const png = (name = 'a.png', size = 4) => new File([new Uint8Array(size)], name, { type: 'image/png' });
const txt = (name = 'a.txt', size = 4) => new File([new Uint8Array(size)], name, { type: 'text/plain' });

function setup(limits: { enabled?: boolean; permission?: boolean; maxFiles?: number } = {}) {
  const client = createMockClient();
  const calls: Call[] = [];
  client.uploadAttachment.mockImplementation(
    (channel: string, file: File, opts: UploadOptions) =>
      new Promise((resolve, reject) => {
        calls.push({
          channel,
          file,
          opts,
          resolve: (id, over) => (resolve({ id, ...over } as Attachment), flushPromises()),
          reject: (err) => (reject(err), flushPromises()),
        });
      }),
  );
  const [active, setActive] = createSignal('general');
  const { uploads, messages, dispose } = createRoot((dispose) => {
    const messages = createMessageStore(client, active);
    const uploads = createUploadStore(client, {
      media: {
        enabled: () => limits.enabled ?? true,
        hasPermission: () => limits.permission ?? true,
        maxUploadBytes: () => 1024,
        maxAttachments: () => limits.maxFiles ?? 10,
      },
      sendMessage: messages.sendMessage,
    });
    return { uploads, messages, dispose };
  });
  const states = (ch = 'general') => uploads.items(ch).map((i) => i.state());
  return { client, calls, uploads, messages, dispose, setActive, states };
}

describe('upload queue', () => {
  it('uploads with progress and becomes ready', async () => {
    const { uploads, calls } = setup();
    const { added, rejected } = uploads.add('general', [txt()]);
    flush();
    const item = uploads.items('general')[0]!;
    expect(rejected).toEqual([]);
    expect(added[0]).toBe(item);
    expect([item.state(), item.progress()]).toEqual(['uploading', 0]);
    calls[0]!.opts.onProgress!({ loaded: 1, total: 3 });
    flush();
    expect(item.progress()).toBe(33);
    await calls[0]!.resolve('a1');
    expect([item.state(), item.progress(), item.attachment()?.id]).toEqual(['ready', 100, 'a1']);
  });

  it('runs at most three uploads at once, across channels', async () => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt('1'), txt('2')]);
    flush();
    uploads.add('random', [txt('3'), txt('4'), txt('5')]);
    flush();
    expect(calls.map((c) => c.file.name)).toEqual(['1', '2', '3']);
    await calls[1]!.resolve('a2');
    expect(calls.map((c) => c.file.name)).toEqual(['1', '2', '3', '4']);
    await calls[0]!.reject(new TypeError('x'));
    expect(calls).toHaveLength(5);
  });

  it('checks size, count, permission and whether media is on before uploading', () => {
    const { uploads, calls } = setup({ maxFiles: 2 });
    const { added, rejected } = uploads.add('general', [txt('big', 1025), txt('none', 0), txt('1'), txt('2'), txt('3')]);
    flush();
    expect(added.map((i) => i.name)).toEqual(['1', '2']);
    expect(rejected.map((r) => [r.file.name, r.message])).toEqual([
      ['big', 'This file is too large. The limit is 1 KB.'],
      ['none', 'This file is empty.'],
      ['3', 'You can attach up to 2 files to a message.'],
    ]);
    expect(calls).toHaveLength(2);
    expect(uploads.items('general')).toHaveLength(2);

    const one = setup({ maxFiles: 1 }).uploads;
    one.add('general', [txt('1')]);
    flush();
    expect(one.add('general', [txt('2')]).rejected[0]!.message).toBe('You can attach one file per message.');

    expect(setup({ enabled: false }).uploads.add('general', [txt()]).rejected[0]!.message).toMatch(/turned off/);
    expect(setup({ permission: false }).uploads.add('general', [txt()]).rejected[0]!.message).toMatch(/permission/);
  });

  it.each([
    [new SharkfinError('HTTP 403: permission denied', 403), "You don't have permission to upload files here."],
    [new SharkfinError('HTTP 413: too big', 413), 'This file is too large. The limit is 1 KB.'],
    [new SharkfinError('HTTP 503: media uploads are disabled', 503), 'File uploads are turned off on this server.'],
    [new SharkfinError('HTTP 503: no healthy upstream', 503), 'The server could not accept this file. Try again.'],
    [new TypeError('Failed to fetch'), 'Upload failed. Check your connection and try again.'],
    [new SyntaxError('bad json'), 'Upload failed. Try again.'],
  ])('explains %s', async (err, message) => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt()]);
    flush();
    await calls[0]!.reject(err);
    const item = uploads.items('general')[0]!;
    expect([item.state(), item.error()]).toEqual(['failed', message]);
  });

  it('retries a failed file', async () => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt()]);
    flush();
    const item = uploads.items('general')[0]!;
    uploads.retry('general', item.id); // Not failed: no second upload.
    expect(calls).toHaveLength(1);
    flush();
    await calls[0]!.reject(new TypeError('x'));
    uploads.retry('general', item.id);
    flush();
    expect([item.state(), item.progress(), item.error()]).toEqual(['uploading', 0, undefined]);
    await calls[1]!.resolve('a1');
    expect(item.state()).toBe('ready');
  });

  it('makes no requests until Retry-After has passed', async () => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt('1'), txt('2'), txt('3'), txt('4')]);
    flush();
    vi.useFakeTimers({ toFake: ['Date'] });
    await calls[0]!.reject(new SharkfinError('HTTP 429: slow', 429, 60));
    const [first, , , fourth] = uploads.items('general');
    expect(first!.error()).toBe('Too many uploads. Try again in 1 minute.');
    expect(fourth!.state()).toBe('failed');
    expect(calls).toHaveLength(3);

    vi.setSystemTime(Date.now() + 50_000);
    uploads.retry('general', first!.id);
    flush();
    expect(first!.error()).toBe('Too many uploads. Try again in 10 seconds.');
    expect(calls).toHaveLength(3);

    vi.setSystemTime(Date.now() + 10_001);
    uploads.retry('general', first!.id);
    flush();
    expect(first!.state()).toBe('uploading');
    expect(calls).toHaveLength(4);
  });

  it('aborts a running upload on remove, and deletes a finished one', async () => {
    const { uploads, calls, client } = setup();
    uploads.add('general', [txt('1'), txt('2')]);
    flush();
    const [a, b] = uploads.items('general');
    uploads.remove('general', a!.id);
    flush();
    expect(calls[0]!.opts.signal!.aborted).toBe(true);
    await calls[0]!.reject(new DOMException('aborted', 'AbortError'));
    expect(client.deletePendingAttachment).not.toHaveBeenCalled();
    await calls[1]!.resolve('b1');
    uploads.remove('general', b!.id);
    flush();
    expect(client.deletePendingAttachment).toHaveBeenCalledWith('general', 'b1');
    expect(uploads.items('general')).toEqual([]);
  });

  it('deletes an upload that finishes after its file was removed', async () => {
    const { uploads, calls, client } = setup();
    client.deletePendingAttachment.mockRejectedValue(new Error('offline'));
    uploads.add('general', [txt()]);
    flush();
    uploads.clear('general');
    flush();
    await calls[0]!.resolve('late');
    expect(uploads.items('general')).toEqual([]);
    expect(client.deletePendingAttachment).toHaveBeenCalledExactlyOnceWith('general', 'late');
  });

  it('frees a removed file’s place for a file added in the same tick', () => {
    const { uploads } = setup({ maxFiles: 1 });
    uploads.add('general', [txt('1')]);
    flush();
    uploads.remove('general', uploads.items('general')[0]!.id);
    // No flush: the removal must count before queues() catches up.
    expect(uploads.items('general')).toEqual([]);
    const { added, rejected } = uploads.add('general', [txt('2')]);
    expect(rejected).toEqual([]);
    expect(added.map((e) => e.name)).toEqual(['2']);
  });

  it('never starts a file removed while waiting', async () => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt('1'), txt('2'), txt('3'), txt('4'), txt('5')]);
    flush();
    uploads.remove('general', uploads.items('general')[3]!.id);
    flush();
    await calls[0]!.resolve('a1');
    expect(calls.map((c) => c.file.name)).toEqual(['1', '2', '3', '5']);
  });

  it('keeps each channel and its running uploads when the channel changes', async () => {
    const { uploads, calls, setActive, states } = setup();
    uploads.add('general', [txt()]);
    flush();
    setActive('random');
    uploads.add('random', [txt(), txt()]);
    flush();
    await calls[0]!.resolve('a1');
    expect(calls[0]!.opts.signal!.aborted).toBe(false);
    expect(states('general')).toEqual(['ready']);
    expect(states('random')).toEqual(['uploading', 'uploading']);
  });

  it('follows a channel rename', async () => {
    const { uploads, calls, client, states } = setup();
    uploads.add('general', [txt()]);
    flush();
    client._emit('channel.renamed', { oldName: 'general', newName: 'lobby' });
    expect(states('general')).toEqual([]);
    await calls[0]!.resolve('a1');
    expect(states('lobby')).toEqual(['ready']);
    uploads.clear('lobby');
    flush();
    expect(client.deletePendingAttachment).toHaveBeenCalledWith('lobby', 'a1');
  });

  it('gives pasted screenshots unique dated names and leaves others alone', () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 11, 15, 14, 3, 22) });
    const { uploads, calls } = setup();
    uploads.add('general', [png('image.png'), png('image.png'), png('image.jpg')]);
    flush();
    expect(uploads.items('general').map((i) => i.name)).toEqual([
      'image-2026-12-15-140322.png',
      'image-2026-12-15-140322-2.png',
      'image.jpg',
    ]);
    expect(calls[0]!.opts.filename).toBe('image-2026-12-15-140322.png');
  });

  it('previews images but not SVG, and revokes the URLs on remove, send and dispose', async () => {
    const { uploads, calls, dispose } = setup();
    const svg = new File(['<svg/>'], 'x.svg', { type: 'image/svg+xml' });
    uploads.add('general', [png('1.png'), png('2.png'), svg, txt()]);
    flush();
    expect(uploads.items('general').map((i) => i.previewUrl)).toEqual(['blob:1', 'blob:2', undefined, undefined]);
    uploads.remove('general', uploads.items('general')[0]!.id);
    flush();
    expect(revokeURL.mock.calls).toEqual([['blob:1']]);
    await calls[0]!.reject(new DOMException('aborted', 'AbortError'));
    for (const [i, call] of calls.slice(1).entries()) await call.resolve(`a${i}`);
    await uploads.send('general', '');
    expect(revokeURL.mock.calls).toEqual([['blob:1'], ['blob:2']]);
    uploads.add('random', [png('3.png')]);
    flush();
    dispose();
    expect(revokeURL.mock.calls).toEqual([['blob:1'], ['blob:2'], ['blob:3']]);
    expect(calls.at(-1)!.opts.signal!.aborted).toBe(true);
  });
});

describe('3D models', () => {
  const stl = () => new File([new Uint8Array(134)], 'part.stl');
  const still = new Blob(['still'], { type: 'image/webp' });

  it('stores the picture before the file is ready, and shows it in the tray', async () => {
    let drawn!: (b: Blob | null) => void;
    modelPoster.mockReturnValue(new Promise((r) => (drawn = r)));
    const { client, uploads, calls } = setup();
    uploads.add('general', [stl()]);
    flush();
    const item = uploads.items('general')[0]!;
    expect(item.previewUrl).toBeUndefined();
    await calls[0]!.resolve('m1', { contentType: 'model/stl' });
    flush();
    expect(item.state()).toBe('uploading');
    drawn(still);
    await flushPromises();
    flush();
    expect(client.setAttachmentPoster).toHaveBeenCalledExactlyOnceWith('general', 'm1', still, expect.anything());
    expect(item.state()).toBe('ready');
    expect(item.previewUrl).toBe('blob:1');
    uploads.remove('general', item.id);
    expect(revokeURL).toHaveBeenCalledExactlyOnceWith('blob:1');
  });

  it('sends the file without a picture when there is none, or it is refused', async () => {
    const { client, uploads, calls } = setup();
    client.setAttachmentPoster.mockRejectedValue(new Error('404'));
    uploads.add('general', [stl()]);
    await calls[0]!.resolve('m1', { contentType: 'model/stl' });
    expect(client.setAttachmentPoster).not.toHaveBeenCalled();
    modelPoster.mockResolvedValue(still);
    uploads.add('general', [stl()]);
    await calls[1]!.resolve('m2', { contentType: 'model/stl' });
    await flushPromises();
    flush();
    expect(client.setAttachmentPoster).toHaveBeenCalledOnce();
    expect(uploads.items('general').map((i) => i.state())).toEqual(['ready', 'ready']);
  });

  it('does not store a picture for a file the server did not take for a model', async () => {
    modelPoster.mockResolvedValue(still);
    const { client, uploads, calls } = setup();
    uploads.add('general', [stl()]);
    await calls[0]!.resolve('m1', { contentType: 'application/octet-stream' });
    flush();
    expect(uploads.items('general')[0]!.state()).toBe('ready');
    expect(client.setAttachmentPoster).not.toHaveBeenCalled();
  });

  it('deletes the upload once when the file is removed while its picture is drawn', async () => {
    let drawn!: (b: Blob | null) => void;
    modelPoster.mockReturnValue(new Promise((r) => (drawn = r)));
    const { client, uploads, calls } = setup();
    uploads.add('general', [stl()]);
    flush();
    await calls[0]!.resolve('m1', { contentType: 'model/stl' });
    flush();
    uploads.remove('general', uploads.items('general')[0]!.id);
    drawn(still);
    await flushPromises();
    expect(client.deletePendingAttachment).toHaveBeenCalledExactlyOnceWith('general', 'm1');
    expect(client.setAttachmentPoster).not.toHaveBeenCalled();
    expect(createURL).not.toHaveBeenCalled();
  });
});

describe('sending with uploads', () => {
  async function ready(s: ReturnType<typeof setup>, ids: string[], channel = 'general') {
    const from = s.calls.length;
    s.uploads.add(channel, ids.map((id) => png(`${id}.png`)));
    flush();
    for (const [i, id] of ids.entries()) await s.calls[from + i]!.resolve(id);
  }

  it('sends the files in order and clears the queue', async () => {
    const s = setup();
    await ready(s, ['a1', 'a2']);
    expect(s.uploads.canSend('general', '')).toBe(true);
    await s.uploads.send('general', '');
    expect(s.client.sendMessage).toHaveBeenCalledWith('general', '', { attachmentIds: ['a1', 'a2'] });
    expect(s.uploads.items('general')).toEqual([]);
    expect(s.client.deletePendingAttachment).not.toHaveBeenCalled();
  });

  it('sends plain text as before, and refuses an empty message', async () => {
    const s = setup();
    await s.uploads.send('general', 'hi');
    expect(s.client.sendMessage).toHaveBeenCalledExactlyOnceWith('general', 'hi');
    expect(s.uploads.canSend('general', '  ')).toBe(false);
    await expect(s.uploads.send('general', '  ')).rejects.toThrow();
    expect(s.client.sendMessage).toHaveBeenCalledTimes(1);
  });

  it('is blocked while a file is uploading or failed', async () => {
    const s = setup();
    s.uploads.add('general', [png()]);
    flush();
    expect(s.uploads.canSend('general', 'hi')).toBe(false);
    await expect(s.uploads.send('general', 'hi')).rejects.toThrow(SendBlockedError);
    await s.calls[0]!.reject(new TypeError('x'));
    await expect(s.uploads.send('general', 'hi')).rejects.toThrow('Remove or retry');
    expect(s.client.sendMessage).not.toHaveBeenCalled();
    expect(s.uploads.canSend('random', 'hi')).toBe(true);
  });

  it('keeps the files when sending fails, and can send them again', async () => {
    const s = setup();
    await ready(s, ['a1']);
    s.client.sendMessage.mockRejectedValueOnce(new Error('client: disconnected'));
    await expect(s.uploads.send('general', 'hi')).rejects.toThrow('disconnected');
    expect(s.states()).toEqual(['ready']);
    expect(s.uploads.items('general')[0]!.sending()).toBe(false);
    expect(revokeURL).not.toHaveBeenCalled();
    await s.uploads.send('general', 'hi');
    expect(s.client.sendMessage).toHaveBeenLastCalledWith('general', 'hi', { attachmentIds: ['a1'] });
  });

  it('sends to the original channel when the user switches mid-send, keeping files added since', async () => {
    const s = setup();
    await ready(s, ['a1']);
    await ready(s, ['r1'], 'random');
    let finish!: (id: number) => void;
    s.client.sendMessage.mockReturnValueOnce(new Promise((r) => (finish = r)));
    const sent = s.uploads.send('general', 'hi');
    flush();
    s.setActive('random');
    flush();
    const item = s.uploads.items('general')[0]!;
    expect(item.sending()).toBe(true);
    s.uploads.remove('general', item.id); // Too late: it's on its way.
    s.uploads.add('general', [png('next.png')]);
    flush();
    flush();
    finish(5);
    await sent;
    expect(s.client.sendMessage).toHaveBeenCalledExactlyOnceWith('general', 'hi', { attachmentIds: ['a1'] });
    expect(s.client.deletePendingAttachment).not.toHaveBeenCalled();
    expect(s.uploads.items('general').map((i) => i.name)).toEqual(['next.png']);
    expect(s.states('random')).toEqual(['ready']);
  });

  it('does not attach the same files to a second message sent meanwhile', async () => {
    const s = setup();
    await ready(s, ['a1']);
    s.client.sendMessage.mockReturnValueOnce(new Promise(() => {}));
    void s.uploads.send('general', 'one');
    await s.uploads.send('general', 'two');
    expect(s.client.sendMessage).toHaveBeenLastCalledWith('general', 'two');
    expect(s.uploads.items('general')).toHaveLength(1);
  });

  it('explains a timeout instead of showing the proxy\'s page', async () => {
    const { uploads, calls } = setup();
    uploads.add('general', [txt()]);
    flush();
    await calls[0]!.reject(new SharkfinError('HTTP 504: <html>Gateway Timeout</html>', 504));
    expect(uploads.items('general')[0]!.error()).toBe('The upload took too long. Try again.');
  });

  it('makes a reload unsafe while files wait', () => {
    setQueuedFiles(0); // left by the tests above
    const { uploads } = setup();
    expect(isUnsafeToReload()).toBe(false);
    uploads.add('general', [txt('a.txt'), txt('b.txt')]);
    flush();
    expect(isUnsafeToReload()).toBe(true);
    uploads.clear('general');
    flush();
    expect(isUnsafeToReload()).toBe(false);
  });
});
