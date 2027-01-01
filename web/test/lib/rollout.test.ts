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

  it('marks reload unsafe while a Live Design pane is open', () => {
    expect(isUnsafeToReload()).toBe(false);

    const pane = document.createElement('section');
    pane.className = 'sf-design-pane';
    document.body.appendChild(pane);
    expect(isUnsafeToReload()).toBe(true);

    pane.remove();
    expect(isUnsafeToReload()).toBe(false);
  });

  it('marks reload unsafe while a question card field holds unsent text, through open shadow roots', () => {
    const card = document.createElement('div');
    card.className = 'sf-question';
    const surface = document.createElement('void-a2ui-surface');
    const surfaceRoot = surface.attachShadow({ mode: 'open' });
    const field = document.createElement('void-input');
    const fieldRoot = field.attachShadow({ mode: 'open' });
    const input = document.createElement('input');
    fieldRoot.appendChild(input);
    surfaceRoot.appendChild(field);
    const choice = document.createElement('input');
    choice.type = 'radio';
    choice.value = 'A';
    choice.checked = true;
    surfaceRoot.appendChild(choice);
    card.appendChild(surface);
    document.body.appendChild(card);

    // A picked option is not unsent text.
    expect(isUnsafeToReload()).toBe(false);

    input.value = 'my other answer';
    expect(isUnsafeToReload()).toBe(true);

    input.value = '  ';
    expect(isUnsafeToReload()).toBe(false);

    const textarea = document.createElement('textarea');
    textarea.value = 'light DOM draft';
    card.appendChild(textarea);
    expect(isUnsafeToReload()).toBe(true);
  });

  it('marks reload unsafe for a bare A2UI surface outside a card', () => {
    const surface = document.createElement('void-a2ui-surface');
    const root = surface.attachShadow({ mode: 'open' });
    const area = document.createElement('textarea');
    area.value = 'draft';
    root.appendChild(area);
    document.body.appendChild(surface);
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

  describe('across remounts', () => {
    const oldBuild = { version: 'v0.27.0', ui_hash: 'hash-1' };
    const newBuild = { version: 'v0.28.0', ui_hash: 'hash-2' };
    let served: Record<string, typeof oldBuild>;
    let events: unknown[];
    const listener = (e: Event) => events.push((e as CustomEvent).detail);

    beforeEach(() => {
      served = { '/ui/health': oldBuild };
      events = [];
      vi.stubGlobal(
        'fetch',
        vi.fn(async (url: string) => ({ ok: true, json: async () => served[url] })),
      );
      window.addEventListener('workfort:update-available', listener);
    });

    afterEach(() => {
      window.removeEventListener('workfort:update-available', listener);
    });

    async function mountOnce(healthUrl = '/ui/health') {
      const stop = startRolloutMonitor(createMockClient(), { healthUrl });
      await flushPromises();
      stop();
    }

    it('fires once when a new build was deployed while unmounted', async () => {
      await mountOnce();
      expect(updateAvailable()).toBeNull();
      expect(events).toHaveLength(0);

      served['/ui/health'] = newBuild;
      await mountOnce();
      const detail = { service: 'sharkfin', ...newBuild };
      expect(updateAvailable()).toEqual(detail);
      expect(events).toEqual([detail]);

      await mountOnce();
      expect(events).toHaveLength(1);
    });

    it('probes again on remount but does not fire for an unchanged build', async () => {
      await mountOnce();
      await mountOnce();
      expect(fetch).toHaveBeenCalledTimes(2);
      expect(updateAvailable()).toBeNull();
      expect(events).toHaveLength(0);
    });

    it('keeps the baseline from a first probe that resolves after unmount', async () => {
      startRolloutMonitor(createMockClient(), { healthUrl: '/ui/health' })();
      await flushPromises();

      served['/ui/health'] = newBuild;
      await mountOnce();
      expect(events).toHaveLength(1);
    });

    it('does not compare builds across forts', async () => {
      served['/forts/b/api/sharkfin/ui/health'] = newBuild;
      await mountOnce();
      await mountOnce('/forts/b/api/sharkfin/ui/health');
      expect(updateAvailable()).toBeNull();
      expect(events).toHaveLength(0);
    });
  });
});
