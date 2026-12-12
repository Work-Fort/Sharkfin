// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { createMockClient, flushPromises } from '../helpers';
import {
  hasFingerprintChanged,
  isUnsafeToReload,
  resetRolloutForTests,
  startRolloutMonitor,
  updateAvailable,
} from '../../src/lib/rollout';

describe('rollout monitor', () => {
  beforeEach(() => {
    resetRolloutForTests();
    document.body.innerHTML = '';
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
    resetRolloutForTests();
  });

  it('detects changes by uiHash or fallback version', () => {
    expect(hasFingerprintChanged({ version: 'v0.27.0', uiHash: 'abc123' }, { version: 'v0.27.0', uiHash: 'abc123' })).toBe(false);
    expect(hasFingerprintChanged({ version: 'v0.27.0', uiHash: 'abc123' }, { version: 'v0.28.0', uiHash: 'def456' })).toBe(true);
    expect(hasFingerprintChanged({ version: 'v0.27.0' }, { version: 'v0.28.0' })).toBe(true);
    expect(hasFingerprintChanged(null, { version: 'v0.28.0' })).toBe(false);
  });

  it('marks reload unsafe while composer has text or modal dialog is open', () => {
    expect(isUnsafeToReload()).toBe(false);

    const compose = document.createElement('void-compose-input') as HTMLElement & { value?: string };
    compose.value = 'unsent work';
    document.body.appendChild(compose);
    expect(isUnsafeToReload()).toBe(true);

    compose.value = '   ';
    expect(isUnsafeToReload()).toBe(false);

    const dlg = document.createElement('void-dialog');
    dlg.setAttribute('open', '');
    document.body.appendChild(dlg);
    expect(isUnsafeToReload()).toBe(true);
  });

  it('emits workfort:update-available on reconnect when /ui/health fingerprint changes', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce({
        ok: true,
        json: async () => ({ version: 'v0.27.0', ui_hash: 'hash-1' }),
      })
      .mockResolvedValueOnce({
        ok: true,
        json: async () => ({ version: 'v0.28.0', ui_hash: 'hash-2' }),
      });
    vi.stubGlobal('fetch', fetchMock);

    const events: unknown[] = [];
    const listener = (e: Event) => events.push((e as CustomEvent).detail);
    window.addEventListener('workfort:update-available', listener);

    const client = createMockClient();
    const stop = startRolloutMonitor(client, { healthUrl: '/ui/health' });
    try {
      await flushPromises();
      expect(updateAvailable()).toBeNull();
      expect(events).toHaveLength(0);

      client._emit('reconnect');
      await flushPromises();

      expect(updateAvailable()).toEqual({
        service: 'sharkfin',
        version: 'v0.28.0',
        ui_hash: 'hash-2',
      });
      expect(events).toEqual([
        {
          service: 'sharkfin',
          version: 'v0.28.0',
          ui_hash: 'hash-2',
        },
      ]);
    } finally {
      window.removeEventListener('workfort:update-available', listener);
      stop();
    }
  });
});
