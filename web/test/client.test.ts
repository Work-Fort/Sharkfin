import { describe, it, expect, beforeEach, afterEach } from 'vitest';
import { getBaseUrl, getClient, getWebSocketUrl, resetClient } from '../src/client';

describe('getWebSocketUrl', () => {
  beforeEach(() => {
    Object.defineProperty(window, 'location', {
      value: {
        protocol: 'https:',
        host: 'app.example.com',
        pathname: '/forts/myfort/chat',
      },
      writable: true,
    });
  });

  it('derives wss URL from HTTPS page', () => {
    expect(getWebSocketUrl()).toBe('wss://app.example.com/forts/myfort/api/sharkfin/ws');
  });

  it('derives ws URL from HTTP page', () => {
    (window.location as any).protocol = 'http:';
    expect(getWebSocketUrl()).toBe('ws://app.example.com/forts/myfort/api/sharkfin/ws');
  });

  it('handles nested chat routes', () => {
    (window.location as any).pathname = '/forts/myfort/chat/dm/alice';
    expect(getWebSocketUrl()).toBe('wss://app.example.com/forts/myfort/api/sharkfin/ws');
  });

  it('sends uploads and media links through the Scope path', () => {
    const client = getClient();
    expect(client.baseUrl).toBe('https://app.example.com/forts/myfort/api/sharkfin');
    expect(client.resolveUrl('/media/a1?sig=x')).toBe('https://app.example.com/forts/myfort/api/sharkfin/media/a1?sig=x');
    resetClient();
  });
});

describe('HTTP addresses', () => {
  const at = (href: string) => {
    const { protocol, host, pathname } = new URL(href);
    Object.defineProperty(window, 'location', { value: { protocol, host, pathname }, writable: true });
  };
  afterEach(() => {
    delete window.__WORKFORT_MEDIA__;
    resetClient();
  });

  it.each([
    ['tauri://localhost/forts/home/chat', 'tauri://localhost/forts/home/api/sharkfin'],
    ['http://tauri.localhost/forts/home/chat', 'http://tauri.localhost/forts/home/api/sharkfin'],
    ['https://tauri.localhost/forts/home/chat', 'https://tauri.localhost/forts/home/api/sharkfin'],
    ['https://scope.example.com/forts/home/chat', 'https://scope.example.com/forts/home/api/sharkfin'],
    ['http://127.0.0.1:16000/ui/', 'http://127.0.0.1:16000'],
  ])('uses the page\'s own origin at %s', (page, base) => {
    at(page);
    expect(getBaseUrl()).toBe(base);
    expect(getClient().baseUrl).toBe(base);
    expect(getClient().resolveUrl('/media/a1')).toBe(`${base}/media/a1`);
  });

  it('uses the desktop app\'s media address for media only', () => {
    at('tauri://localhost/forts/home/chat');
    window.__WORKFORT_MEDIA__ = {
      baseUrl: (fort, service) => `http://127.0.0.1:4000/forts/${fort}/api/${service}`,
      uploadHeaders: { 'X-Secret': 's' },
    };
    const client = getClient();
    expect(client.baseUrl).toBe('tauri://localhost/forts/home/api/sharkfin');
    expect(client.resolveUrl('/media/a1')).toBe('http://127.0.0.1:4000/forts/home/api/sharkfin/media/a1');
    expect(client.resolveUrl('https://s3.example/a1')).toBe('https://s3.example/a1');
  });
});
