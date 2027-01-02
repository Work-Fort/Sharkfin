// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { flush } from 'solid-js';
import { clearDraft, resetDrafts, saveDraft } from '../../src/lib/drafts';
import { createOutbox } from '../../src/stores/outbox';
import { createMockClient, fakeOutboxHost, fakePreferences, flushPromises } from '../helpers';
import {
  hasFingerprintChanged,
  isUnsafeToReload,
  resetRolloutForTests,
  startRolloutMonitor,
  syncMfeBusyAttribute,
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

  it('marks reload unsafe while a draft of any channel is kept in the page only', () => {
    saveDraft('another-channel', 'half a thought');
    expect(isUnsafeToReload()).toBe(true);
    clearDraft('another-channel');
    expect(isUnsafeToReload()).toBe(false);

    window.__WORKFORT_PREFERENCES__ = fakePreferences({}).bridge;
    try {
      saveDraft('another-channel', 'saved');
      expect(isUnsafeToReload()).toBe(false);
      saveDraft('another-channel', 'x'.repeat(10_000));
      expect(isUnsafeToReload(), 'too long to be saved').toBe(true);
    } finally {
      resetDrafts();
      delete window.__WORKFORT_PREFERENCES__;
    }
  });

  it('marks reload unsafe while an unsent message is kept in the page only', async () => {
    for (const host of [undefined, fakeOutboxHost().bridge]) {
      window.__WORKFORT_OUTBOX__ = host;
      const box = createOutbox({ base: () => '/' });
      box.setUser('alice');
      await box.send('general', 'one');
      expect(isUnsafeToReload()).toBe(!host);
      flush();
      for (const i of box.items()) box.cancel(i.id);
      expect(isUnsafeToReload()).toBe(false);
      box.dispose();
    }
    delete window.__WORKFORT_OUTBOX__;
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

  describe('focus in a card field', () => {
    const settle = () => new Promise<void>((r) => setTimeout(r, 0));
    let stop: (() => void) | undefined;
    let app: HTMLElement;

    beforeEach(() => {
      app = document.createElement('div');
      document.body.appendChild(app);
      // No help from the fallback timer: the events alone must be enough.
      stop = syncMfeBusyAttribute(app, { fallbackMs: 60_000 });
    });

    afterEach(() => stop?.());

    /** `<container><void-a2ui-surface>#shadow<host>#shadow<field>`, as Voidable draws a card's field. */
    function shadowField<K extends 'textarea' | 'input'>(container: string, tag: K): HTMLElementTagNameMap[K] {
      const card = document.createElement('div');
      card.className = container;
      const surface = document.createElement('void-a2ui-surface');
      const host = document.createElement(`void-${tag}`);
      const field = document.createElement(tag);
      host.attachShadow({ mode: 'open' }).appendChild(field);
      surface.attachShadow({ mode: 'open' }).appendChild(host);
      card.appendChild(surface);
      app.appendChild(card);
      return field;
    }

    async function expectBusy(busy: boolean) {
      await settle();
      expect(isUnsafeToReload()).toBe(busy);
      expect(app.getAttribute('data-wf-busy')).toBe(busy ? 'true' : null);
    }

    for (const container of ['sf-question', 'sf-agent-card', 'sf-decisions', 'plain']) {
      for (const tag of ['textarea', 'input'] as const) {
        it(`is busy in an empty ${tag} through shadow roots (.${container})`, async () => {
          const field = shadowField(container, tag);
          await expectBusy(false);

          field.focus();
          await expectBusy(true);
          field.blur();
          await expectBusy(false);

          field.focus();
          field.value = 'dictated';
          field.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
          field.blur();
          await expectBusy(true);
        });
      }
    }

    it('is busy in an empty light DOM notes field on the Decisions page', async () => {
      const page = document.createElement('div');
      page.className = 'sf-decisions';
      const notes = document.createElement('textarea');
      page.appendChild(notes);
      app.appendChild(page);
      notes.focus();
      await expectBusy(true);
      notes.blur();
      await expectBusy(false);
      notes.value = 'draft';
      expect(isUnsafeToReload()).toBe(true);
    });

    it('is busy in an empty contenteditable, but not on a button, a pick or a read-only field', async () => {
      const card = document.createElement('div');
      card.className = 'sf-question';
      card.innerHTML =
        '<div contenteditable="true" tabindex="0"></div><button></button><input type="radio"><textarea readonly></textarea>';
      app.appendChild(card);
      const [editable, ...others] = [...card.children] as HTMLElement[];
      editable!.focus();
      await expectBusy(true);
      for (const el of others) {
        el.focus();
        expect(document.activeElement).toBe(el);
        await expectBusy(false);
      }
    });

    it('stays busy while the focus moves between two empty fields', async () => {
      const first = shadowField('sf-question', 'textarea');
      const second = shadowField('sf-question', 'input');
      first.focus();
      await expectBusy(true);

      const seen: Array<string | null> = [];
      const observer = new MutationObserver(() => seen.push(app.getAttribute('data-wf-busy')));
      observer.observe(app, { attributes: true, attributeFilter: ['data-wf-busy'] });
      first.blur();
      await Promise.resolve();
      second.focus();
      await expectBusy(true);
      observer.disconnect();
      expect(seen).toEqual([]);
    });

    it('reads the value of void-textarea and void-input hosts', () => {
      for (const tag of ['void-textarea', 'void-input']) {
        const card = document.createElement('div');
        card.className = 'sf-question';
        const host = document.createElement(tag) as HTMLElement & { value?: string };
        card.appendChild(host);
        app.appendChild(card);
        expect(isUnsafeToReload()).toBe(false);
        host.value = 'draft';
        expect(isUnsafeToReload()).toBe(true);
        card.remove();
      }
    });

    it('lets a focused empty main composer reload, but not one with text or an active composition', async () => {
      const compose = document.createElement('void-compose-input') as HTMLElement & { value?: string };
      const area = document.createElement('textarea');
      compose.appendChild(area);
      compose.value = '';
      app.appendChild(compose);
      area.focus();
      expect(document.activeElement).toBe(area);
      await expectBusy(false);

      area.dispatchEvent(new Event('compositionstart', { bubbles: true, composed: true }));
      await expectBusy(true);
      area.dispatchEvent(new Event('compositionend', { bubbles: true, composed: true }));
      await expectBusy(false);

      // Removed while composing: no compositionend, and no lasting pause.
      area.dispatchEvent(new Event('compositionstart', { bubbles: true, composed: true }));
      await expectBusy(true);
      area.remove();
      await expectBusy(false);

      compose.value = 'unsent';
      compose.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
      await expectBusy(true);
    });

    it('is busy while a lightbox is open', async () => {
      const lightbox = document.createElement('void-lightbox');
      app.appendChild(lightbox);
      await expectBusy(false);
      lightbox.setAttribute('open', '');
      await expectBusy(true);
      lightbox.removeAttribute('open');
      await expectBusy(false);
    });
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
