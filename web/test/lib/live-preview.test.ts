// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPreview, endPreview, previewFailure, previewsUrl, readPreview } from '../../src/lib/live-preview';

const PAGE = 'https://fort.example';
const answer = { preview_id: 'pv-1', origin: 'https://pv-1.apps.example', launch_url: 'https://pv-1.apps.example/launch/#t', expires_at: '2026-12-31T12:00:00Z' };

describe('live previews', () => {
  beforeEach(() => history.replaceState(null, '', '/forts/home/chat'));
  afterEach(() => {
    vi.unstubAllGlobals();
    history.replaceState(null, '', '/');
  });

  it('are opened through Scope only', () => {
    expect(previewsUrl('/forts/home/chat')).toBe('/forts/home/api/previews');
    expect(previewsUrl('/ui/')).toBeNull();
  });

  it('never run on the origin of the page or at another kind of address', () => {
    expect(readPreview(answer, PAGE)).toMatchObject({ id: 'pv-1', origin: 'https://pv-1.apps.example', launchUrl: answer.launch_url });
    for (const launch_url of [`${PAGE}/x`, 'javascript:alert(1)', 'data:text/html,x', '', undefined]) {
      expect(readPreview({ ...answer, launch_url }, PAGE)).toBeNull();
    }
    expect(readPreview(null, PAGE)).toBeNull();
  });

  it('send only the reference, and end by ID while the page goes away', async () => {
    const fetch = vi.fn(async (_url: string, _init: RequestInit) => new Response(JSON.stringify(answer), { status: 201 }));
    vi.stubGlobal('fetch', fetch);
    await createPreview('prv_1');
    expect(fetch.mock.calls[0]![0]).toBe('/forts/home/api/previews');
    expect(JSON.parse(fetch.mock.calls[0]![1].body as string)).toEqual({ preview_ref: 'prv_1' });
    endPreview('pv/1');
    expect(fetch.mock.calls[1]).toMatchObject(['/forts/home/api/previews/pv%2F1', { method: 'DELETE', keepalive: true }]);
  });

  it.each([[409, 'unavailable'], [403, 'gone'], [404, 'gone'], [502, 'failed']])('takes %i for %s', async (status, problem) => {
    vi.stubGlobal('fetch', async () => new Response('{}', { status }));
    await expect(createPreview('prv_1')).rejects.toMatchObject({ problem });
  });

  it('believe a failure only from their own frame and origin', () => {
    const frame = {} as Window;
    const e = { data: { type: 'workfort.preview.failed', code: 'cookie_dropped' }, origin: answer.origin, source: frame };
    expect(previewFailure(e, frame, answer.origin)).toBe('cookie_dropped');
    expect(previewFailure({ ...e, origin: PAGE }, frame, answer.origin)).toBeNull();
    expect(previewFailure({ ...e, source: {} as Window }, frame, answer.origin)).toBeNull();
    expect(previewFailure({ ...e, data: null }, frame, answer.origin)).toBeNull();
  });
});
