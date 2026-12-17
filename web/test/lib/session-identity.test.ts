// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { flush } from 'solid-js';
import {
  ensureSessionIdentity,
  resetSessionIdentity,
  sessionUsername,
} from '../../src/lib/session-identity';

function sessionResponse(username: string): Response {
  return new Response(JSON.stringify({ identity: { username } }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('session identity (module-federation mode)', () => {
  beforeEach(() => {
    resetSessionIdentity();
    history.replaceState(null, '', '/chat');
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    resetSessionIdentity();
    history.replaceState(null, '', '/');
  });

  it('fetches the session once for concurrent callers (chat + sidebar roots)', async () => {
    const fetchMock = vi.fn().mockResolvedValue(sessionResponse('alice'));
    vi.stubGlobal('fetch', fetchMock);

    const [a, b] = await Promise.all([ensureSessionIdentity(), ensureSessionIdentity()]);
    await ensureSessionIdentity();

    expect(a).toBe('alice');
    expect(b).toBe('alice');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/auth/session', { credentials: 'same-origin' });
    expect(sessionUsername()).toBe('alice');
  });

  it('retries after a 200 response with an empty username instead of caching it', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(sessionResponse(''))
      .mockResolvedValueOnce(sessionResponse('alice'));
    vi.stubGlobal('fetch', fetchMock);

    expect(await ensureSessionIdentity()).toBe('');
    expect(sessionUsername()).toBe('');
    expect(await ensureSessionIdentity()).toBe('alice');
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(sessionUsername()).toBe('alice');
  });

  it('goes through the Scope BFF prefix when mounted under /forts/<fort>', async () => {
    history.replaceState(null, '', '/forts/home/chat');
    const fetchMock = vi.fn().mockResolvedValue(sessionResponse('alice'));
    vi.stubGlobal('fetch', fetchMock);

    await ensureSessionIdentity();

    expect(fetchMock).toHaveBeenCalledWith('/forts/home/api/sharkfin/api/v1/auth/session', {
      credentials: 'same-origin',
    });
  });

  it('clears and refetches when the fort changes', async () => {
    history.replaceState(null, '', '/forts/one/chat');
    let resolveSecond!: (r: Response) => void;
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(sessionResponse('alice'))
      .mockImplementationOnce(() => new Promise<Response>((r) => { resolveSecond = r; }));
    vi.stubGlobal('fetch', fetchMock);

    await ensureSessionIdentity();
    expect(sessionUsername()).toBe('alice');

    history.replaceState(null, '', '/forts/two/chat');
    const pending = ensureSessionIdentity();
    flush();
    expect(sessionUsername()).toBe('');
    resolveSecond(sessionResponse('alice2'));
    await pending;

    expect(fetchMock).toHaveBeenLastCalledWith('/forts/two/api/sharkfin/api/v1/auth/session', {
      credentials: 'same-origin',
    });
    expect(sessionUsername()).toBe('alice2');
  });

  it('retries after a failed lookup', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response('', { status: 502 }))
      .mockResolvedValueOnce(sessionResponse('alice'));
    vi.stubGlobal('fetch', fetchMock);

    expect(await ensureSessionIdentity()).toBe('');
    expect(sessionUsername()).toBe('');
    expect(await ensureSessionIdentity()).toBe('alice');
    expect(sessionUsername()).toBe('alice');
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('ignores a response that lands after a reset', async () => {
    let resolve!: (r: Response) => void;
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>((r) => { resolve = r; })));

    const pending = ensureSessionIdentity();
    resetSessionIdentity();
    resolve(sessionResponse('alice'));
    await pending;

    expect(sessionUsername()).toBe('');
  });
});
