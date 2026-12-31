// SPDX-License-Identifier: Apache-2.0
// Running previews of live designs. Scope has one call for them that is the same in a browser and in its apps, and
// says itself which page may frame the preview: see "Live Design previews" in its service contract.

/** What to load for a preview. `launchUrl` works once and is a secret: never store, log or send it. */
export interface Preview {
  id: string;
  origin: string;
  launchUrl: string;
  /** In milliseconds since 1970, or NaN. */
  expiresAt: number;
}

/**
 * Why there is no preview. `unavailable`: this Fort has none. `gone`: it has stopped, or the reader may not see it.
 * `failed`: maybe later.
 */
export type PreviewProblem = 'unavailable' | 'gone' | 'failed';

export class PreviewError extends Error {
  constructor(readonly problem: PreviewProblem) {
    super(problem);
  }
}

/** Where the Fort of this page opens previews, or null outside of Scope. */
export function previewsUrl(pathname: string = location.pathname): string | null {
  const fort = /^\/forts\/([^/]+)/.exec(pathname)?.[1];
  return fort ? `/forts/${fort}/api/previews` : null;
}

export function previewProblem(status: number): PreviewProblem {
  if (status === 409) return 'unavailable';
  return status === 403 || status === 404 ? 'gone' : 'failed';
}

/** Reads the answer to a new preview, or returns null. Only an origin other than the page's may run a preview's scripts. */
export function readPreview(body: unknown, pageOrigin: string = location.origin): Preview | null {
  const p = (body ?? {}) as Record<string, unknown>;
  if (typeof p.preview_id !== 'string' || !p.preview_id || typeof p.launch_url !== 'string') return null;
  try {
    const url = new URL(p.launch_url);
    if (!/^https?:$/.test(url.protocol) || url.origin === pageOrigin) return null;
    return { id: p.preview_id, origin: url.origin, launchUrl: p.launch_url, expiresAt: Date.parse(String(p.expires_at)) };
  } catch {
    return null;
  }
}

/** Opens a new preview with the reader's own sign-in. Throws a PreviewError. */
export async function createPreview(ref: string): Promise<Preview> {
  const url = previewsUrl();
  if (!url) throw new PreviewError('unavailable');
  let res: Response;
  let body: unknown;
  try {
    res = await fetch(url, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ preview_ref: ref }),
    });
    body = res.ok ? await res.json() : null;
  } catch {
    throw new PreviewError('failed');
  }
  if (!res.ok) throw new PreviewError(previewProblem(res.status));
  const preview = readPreview(body);
  if (!preview) throw new PreviewError('failed');
  return preview;
}

/** Ends a preview, also while the page goes away. One that can't be ended here runs out by itself. */
export function endPreview(id: string): void {
  const url = previewsUrl();
  if (url) void fetch(`${url}/${encodeURIComponent(id)}`, { method: 'DELETE', credentials: 'same-origin', keepalive: true }).catch(() => {});
}

/** The code with which a preview's frame says that it can't open, or null for any other message. */
export function previewFailure(e: Pick<MessageEvent, 'data' | 'origin' | 'source'>, frame: Window | null | undefined, origin: string): string | null {
  if (!frame || e.source !== frame || e.origin !== origin) return null;
  const data = e.data as { type?: unknown; code?: unknown } | null;
  return data?.type === 'workfort.preview.failed' && typeof data.code === 'string' ? data.code : null;
}
