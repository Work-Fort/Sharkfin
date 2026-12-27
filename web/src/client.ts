// SPDX-License-Identifier: Apache-2.0
import { SharkfinClient, type ClientOptions } from '@workfort/sharkfin-client';

/**
 * Derive the WebSocket URL from the current page URL.
 * The BFF proxies /forts/{fort}/api/sharkfin/ws → daemon WS endpoint.
 */
export function getWebSocketUrl(): string {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const match = location.pathname.match(/^\/forts\/([^/]+)/);
  if (match) {
    return `${proto}//${location.host}/forts/${match[1]}/api/sharkfin/ws`;
  }
  // Direct daemon access (e2e tests, standalone mode).
  return `${proto}//${location.host}/ws`;
}

export { getUIHealthUrl } from './lib/rollout';

/**
 * Derive the API base path prefix (empty string in standalone mode, or the
 * Scope BFF fort proxy prefix when mounted under /forts/{fort}/...).
 */
export function getApiBaseUrl(): string {
  if (typeof location === 'undefined') return '';
  const match = location.pathname.match(/^\/forts\/([^/]+)/);
  if (match) {
    return `/forts/${match[1]}/api/sharkfin`;
  }
  return '';
}

/** HTTP address of the daemon on the page's own origin, which on desktop is "tauri://localhost". */
export function getBaseUrl(): string {
  // Not location.origin: that is "null" for custom schemes in some engines.
  return `${location.protocol}//${location.host}${getApiBaseUrl()}`;
}

declare global {
  interface Window {
    /** Set by Scope's desktop app, whose normal address can't stream media. Absent on the web. */
    __WORKFORT_MEDIA__?: {
      baseUrl(fort: string, service: string): string;
      /** Secret. For POST, PUT and DELETE to `baseUrl` only. */
      uploadHeaders: Record<string, string>;
    };
  }
}

/** Where attachments are uploaded, deleted and loaded, if not at getBaseUrl(). */
export function getMediaOptions(): Pick<ClientOptions, 'mediaBaseUrl' | 'uploadHeaders'> {
  const fort = location.pathname.match(/^\/forts\/([^/]+)/)?.[1];
  const media = window.__WORKFORT_MEDIA__;
  if (!media || !fort) return {};
  return { mediaBaseUrl: media.baseUrl(fort, 'sharkfin'), uploadHeaders: media.uploadHeaders };
}

let _client: SharkfinClient | null = null;

/** Get or create the singleton SharkfinClient. */
export function getClient(): SharkfinClient {
  if (!_client) {
    _client = new SharkfinClient(getWebSocketUrl(), {
      baseUrl: getBaseUrl(),
      ...getMediaOptions(),
      reconnect: (attempt) => Math.min(1000 * 2 ** attempt, 5000),
    });
  }
  return _client;
}

/** Reset the singleton (for tests). */
export function resetClient(): void {
  _client?.close();
  _client = null;
}
