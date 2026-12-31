// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach, vi } from 'vitest';

vi.mock('../src/components/chat', () => ({
  SharkfinChat: () => <void-compose-input />,
}));
vi.mock('../src/lib/session-identity', () => ({
  ensureSessionIdentity: () => Promise.resolve(''),
  sessionUsername: () => '',
}));
vi.mock('../src/stores', () => ({
  getStores: () => ({}),
  connectionState: () => 'connected',
  loading: () => true,
  setCurrentUsername: () => {},
}));
vi.mock('../src/client', () => ({ getClient: () => ({}) }));

import { manifest, mount, unmount } from '../src/index';

const settle = () => new Promise<void>((r) => setTimeout(r, 0));

describe('MFE mount/unmount data-wf-busy', () => {
  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('mirrors isUnsafeToReload() onto the MFE root and clears it on unmount', async () => {
    const el = document.createElement('div');
    document.body.appendChild(el);
    mount(el, { connected: true });
    expect(el.hasAttribute('data-wf-busy')).toBe(false);

    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };
    expect(compose).toBeTruthy();
    compose.value = 'typing';
    compose.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
    await settle();
    expect(el.getAttribute('data-wf-busy')).toBe('true');

    unmount(el);
    expect(el.hasAttribute('data-wf-busy')).toBe(false);
  });
});

describe('MFE manifest', () => {
  it('ManifestAdvertisesSharkfinLabel', () => {
    expect(manifest.label).toBe('Sharkfin');
    expect(manifest.name).toBe('sharkfin');
    expect(manifest.route).toBe('/chat');
  });
});
