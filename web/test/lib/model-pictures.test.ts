// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest';

const modelPoster = vi.hoisted(() => vi.fn());
vi.mock('../../src/lib/model-poster', () => ({ modelPoster }));

let modelPicture: typeof import('../../src/lib/model-pictures').modelPicture;
const file = () => vi.fn(async (_signal: AbortSignal) => new ArrayBuffer(8));
const sized = (bytes: number) => new Blob([new Uint8Array(bytes)]);
const never = new AbortController().signal;

beforeEach(async () => {
  // Each test has a cache of its own.
  vi.resetModules();
  ({ modelPicture } = await import('../../src/lib/model-pictures'));
  modelPoster.mockReset().mockImplementation(async () => sized(10));
});
afterEach(() => vi.restoreAllMocks());

describe('modelPicture', () => {
  it('draws a model once for all who ask, together or later', async () => {
    const fetchFile = file();
    const [a, b] = await Promise.all([modelPicture('m', 'a.stl', fetchFile, never), modelPicture('m', 'a.stl', fetchFile, never)]);
    expect(a).toBeInstanceOf(Blob);
    expect(b).toBe(a);
    expect(await modelPicture('m', 'a.stl', fetchFile, never)).toBe(a);
    expect(fetchFile).toHaveBeenCalledTimes(1);
    expect(modelPoster).toHaveBeenCalledTimes(1);
  });

  it('fetches a file only once the one before is drawn', async () => {
    let done!: (b: Blob) => void;
    modelPoster.mockImplementationOnce(() => new Promise((r) => (done = r)));
    const second = file();
    const a = modelPicture('a', 'a.stl', file(), never);
    const b = modelPicture('b', 'b.stl', second, never);
    await vi.waitFor(() => expect(modelPoster).toHaveBeenCalledTimes(1));
    expect(second).not.toHaveBeenCalled();
    done(sized(1));
    await Promise.all([a, b]);
    expect(second).toHaveBeenCalledTimes(1);
  });

  it('stops when nobody waits any more, not before', async () => {
    let signal!: AbortSignal;
    const fetchFile = vi.fn((s: AbortSignal) => {
      signal = s;
      return new Promise<ArrayBuffer>((_, reject) => s.addEventListener('abort', () => reject(s.reason)));
    });
    const [one, two] = [new AbortController(), new AbortController()];
    const a = modelPicture('m', 'a.stl', fetchFile, one.signal);
    const b = modelPicture('m', 'a.stl', fetchFile, two.signal);
    await vi.waitFor(() => expect(fetchFile).toHaveBeenCalledTimes(1));
    one.abort();
    expect(await a).toBeNull();
    expect(signal.aborted).toBe(false);
    two.abort();
    expect(await b).toBeNull();
    expect(signal.aborted).toBe(true);
    // The next is not held up, and the same model can be asked for again.
    expect(await modelPicture('m', 'a.stl', file(), never)).toBeInstanceOf(Blob);
  });

  it('gives none when the file cannot be fetched or drawn, and tries again the next time', async () => {
    expect(await modelPicture('m', 'a.stl', () => Promise.reject(new Error('gone')), never)).toBeNull();
    expect(modelPoster).not.toHaveBeenCalled();
    modelPoster.mockResolvedValueOnce(null);
    expect(await modelPicture('m', 'a.stl', file(), never)).toBeNull();
    expect(await modelPicture('m', 'a.stl', file(), never)).toBeInstanceOf(Blob);
  });

  it('keeps the 40 pictures used last', async () => {
    for (let i = 0; i < 40; i++) await modelPicture(`m${i}`, 'a.stl', file(), never);
    const [first, second] = [file(), file()];
    await modelPicture('m0', 'a.stl', first, never);
    await modelPicture('m40', 'a.stl', file(), never);
    await modelPicture('m0', 'a.stl', first, never);
    expect(first).not.toHaveBeenCalled();
    await modelPicture('m1', 'a.stl', second, never);
    expect(second).toHaveBeenCalledTimes(1);
  });

  it('keeps no more than 10 MB of them', async () => {
    modelPoster.mockImplementation(async () => sized(4 * 1024 * 1024));
    for (const id of ['a', 'b', 'c']) await modelPicture(id, 'a.stl', file(), never);
    const [a, c] = [file(), file()];
    await modelPicture('c', 'a.stl', c, never);
    await modelPicture('a', 'a.stl', a, never);
    expect(c).not.toHaveBeenCalled();
    expect(a).toHaveBeenCalledTimes(1);
  });
});
