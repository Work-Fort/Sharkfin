// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { syncMfeBusyAttribute } from '../../src/lib/rollout';

const settle = () => new Promise<void>((r) => setTimeout(r, 0));

describe('syncMfeBusyAttribute', () => {
  let root: HTMLElement;

  beforeEach(() => {
    document.body.innerHTML = '';
    root = document.createElement('div');
    document.body.appendChild(root);
  });

  afterEach(() => {
    vi.useRealTimers();
    document.body.innerHTML = '';
  });

  it('sets data-wf-busy while the composer has text and removes it when cleared', async () => {
    const stop = syncMfeBusyAttribute(root);
    expect(root.hasAttribute('data-wf-busy')).toBe(false);

    const compose = document.createElement('void-compose-input') as HTMLElement & { value?: string };
    root.appendChild(compose);
    compose.value = 'unsent';
    compose.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
    await settle();
    expect(root.getAttribute('data-wf-busy')).toBe('true');

    compose.value = '  ';
    compose.dispatchEvent(new Event('input', { bubbles: true, composed: true }));
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);
    stop();
  });

  it('tracks dialogs/drawers opened anywhere in the document (e.g. sidebar dialogs)', async () => {
    const stop = syncMfeBusyAttribute(root);
    const sidebar = document.createElement('div');
    document.body.appendChild(sidebar);
    const dlg = document.createElement('void-dialog');
    sidebar.appendChild(dlg);
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);

    dlg.setAttribute('open', '');
    await settle();
    expect(root.getAttribute('data-wf-busy')).toBe('true');

    dlg.removeAttribute('open');
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);

    const drawer = document.createElement('void-drawer');
    drawer.setAttribute('open', '');
    document.body.appendChild(drawer);
    await settle();
    expect(root.getAttribute('data-wf-busy')).toBe('true');
    stop();
  });

  it('tracks a Live Design pane mounting and unmounting, without waiting for the fallback timer', async () => {
    const stop = syncMfeBusyAttribute(root, { fallbackMs: 60_000 });
    const view = document.createElement('div');
    root.appendChild(view);
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);

    const pane = document.createElement('section');
    pane.className = 'sf-design-pane';
    view.appendChild(pane);
    await settle();
    expect(root.getAttribute('data-wf-busy')).toBe('true');

    pane.remove();
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);
    stop();
  });

  it('fallback timer catches programmatic composer clears', async () => {
    vi.useFakeTimers();
    const compose = document.createElement('void-compose-input') as HTMLElement & { value?: string };
    compose.value = 'draft';
    root.appendChild(compose);
    const stop = syncMfeBusyAttribute(root, { fallbackMs: 500 });
    expect(root.getAttribute('data-wf-busy')).toBe('true');

    compose.value = '';
    await vi.advanceTimersByTimeAsync(600);
    expect(root.hasAttribute('data-wf-busy')).toBe(false);
    stop();
  });

  it('always removes data-wf-busy and stops reacting on cleanup', async () => {
    const dlg = document.createElement('void-dialog');
    dlg.setAttribute('open', '');
    document.body.appendChild(dlg);
    const stop = syncMfeBusyAttribute(root);
    expect(root.getAttribute('data-wf-busy')).toBe('true');

    stop();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);

    dlg.removeAttribute('open');
    dlg.setAttribute('open', '');
    await settle();
    expect(root.hasAttribute('data-wf-busy')).toBe(false);
  });
});
