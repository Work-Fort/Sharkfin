// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { SoundToggleButton } from '../../src/components/sound-toggle';
import { resetSoundStateForTests, setSoundEnabled, soundEnabled, toggleSound } from '../../src/lib/sound';
import { fakeSoundBridge } from '../helpers';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  const dispose = render(component, container);
  return { container, dispose };
}

const MUTED_PATH = 'line[x1="22"]';
const SOUND_PATH = 'path[d^="M15.54"]';

function setHostMuted(value: boolean | undefined) {
  const w = window as { __WORKFORT_NOTIFICATIONS_MUTED__?: unknown };
  if (value === undefined) delete w.__WORKFORT_NOTIFICATIONS_MUTED__;
  else w.__WORKFORT_NOTIFICATIONS_MUTED__ = value;
}

function dispatchHostMuted(muted: boolean) {
  setHostMuted(muted);
  window.dispatchEvent(new CustomEvent('workfort:notifications-muted', { detail: { muted } }));
}

describe('SoundToggleButton', () => {
  const storage = new Map<string, string>();

  beforeEach(() => {
    storage.clear();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => storage.get(k) ?? null,
      setItem: (k: string, v: string) => void storage.set(k, v),
      removeItem: (k: string) => void storage.delete(k),
    });
    resetSoundStateForTests();
    delete (window as { AudioContext?: unknown }).AudioContext;
  });

  afterEach(() => {
    setHostMuted(undefined);
    vi.unstubAllGlobals();
  });

  it('renders sound state and emits onToggle on void-click', () => {
    const onToggle = vi.fn();
    const { container: enabledEl } = renderInto(() => (
      <SoundToggleButton enabled={true} showLabel={true} onToggle={onToggle} />
    ));
    const btn = enabledEl.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(btn).toBeTruthy();
    expect(btn.getAttribute('aria-pressed')).toBe('true');
    expect(btn.hasAttribute('aria-disabled')).toBe(false);
    expect(btn.getAttribute('title')).toBe('Mute notification sound');
    expect(btn.textContent).toContain('Sound');

    btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onToggle).toHaveBeenCalledOnce();

    const { container: mutedEl } = renderInto(() => (
      <SoundToggleButton enabled={false} showLabel={true} onToggle={onToggle} />
    ));
    const mutedBtn = mutedEl.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(mutedBtn.getAttribute('aria-pressed')).toBe('false');
    expect(mutedBtn.textContent).toContain('Muted');
  });

  it('shows muted and is inert while Scope mutes notifications, whatever the stored preference', () => {
    setHostMuted(true);
    const onToggle = vi.fn(() => toggleSound());
    const { container, dispose } = renderInto(() => (
      <SoundToggleButton enabled={soundEnabled()} showLabel={true} onToggle={onToggle} />
    ));
    const btn = container.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(btn.querySelector(MUTED_PATH)).toBeTruthy();
    expect(btn.querySelector(SOUND_PATH)).toBeNull();
    expect(btn.textContent).toContain('Muted');
    expect(btn.getAttribute('aria-pressed')).toBe('false');
    expect(btn.getAttribute('aria-disabled')).toBe('true');
    expect(btn.getAttribute('title')).toBe('Muted in WorkFort settings');
    expect(btn.getAttribute('aria-label')).toBe('Muted in WorkFort settings');

    btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onToggle).not.toHaveBeenCalled();
    expect(soundEnabled()).toBe(true);
    expect(storage.has('sharkfin:sound')).toBe(false);
    dispose();
  });

  it('goes back to the stored preference when Scope unmutes, and follows a later mute', () => {
    setSoundEnabled(false);
    setHostMuted(true);
    const onToggle = vi.fn(() => toggleSound());
    const { container, dispose } = renderInto(() => (
      <SoundToggleButton enabled={soundEnabled()} showLabel={true} onToggle={onToggle} />
    ));
    const btn = () => container.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(btn().getAttribute('aria-disabled')).toBe('true');

    dispatchHostMuted(false);
    expect(btn().hasAttribute('aria-disabled')).toBe(false);
    expect(btn().getAttribute('title')).toBe('Muted: enable notification sound (plays preview)');
    expect(btn().textContent).toContain('Muted');

    setSoundEnabled(true);
    flush();
    expect(btn().querySelector(SOUND_PATH)).toBeTruthy();
    expect(btn().textContent).toContain('Sound');

    dispatchHostMuted(true);
    expect(btn().querySelector(MUTED_PATH)).toBeTruthy();
    expect(btn().getAttribute('aria-disabled')).toBe('true');
    dispose();
  });

  it('standalone (global never set): enabled preference shows Sound and toggles', () => {
    const [enabled, setEnabled] = createSignal(true);
    const onToggle = vi.fn(() => setEnabled((v) => !v));
    const { container, dispose } = renderInto(() => (
      <SoundToggleButton enabled={enabled()} onToggle={onToggle} />
    ));
    const btn = container.querySelector('void-button.sf-sound-toggle') as HTMLElement;
    expect(btn.querySelector(SOUND_PATH)).toBeTruthy();
    expect(btn.hasAttribute('aria-disabled')).toBe(false);
    btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onToggle).toHaveBeenCalledOnce();
    expect(btn.querySelector(MUTED_PATH)).toBeTruthy();
    dispose();
  });

  it('shows and follows the mute Scope keeps, and unsubscribes on unmount', () => {
    const scope = fakeSoundBridge(['sharkfin']);
    const w = window as { __WORKFORT_SOUNDS__?: unknown };
    w.__WORKFORT_SOUNDS__ = scope.bridge;
    try {
      const { container, dispose } = renderInto(() => (
        <SoundToggleButton enabled={soundEnabled()} onToggle={() => toggleSound()} />
      ));
      flush();
      const btn = () => container.querySelector('void-button.sf-sound-toggle') as HTMLElement;
      expect(btn().querySelector(MUTED_PATH)).toBeTruthy();
      expect(btn().hasAttribute('aria-disabled')).toBe(false);

      scope.change('sharkfin', false);
      flush();
      expect(btn().querySelector(SOUND_PATH)).toBeTruthy();

      btn().dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      flush();
      expect(scope.setCalls).toEqual([['sharkfin', true]]);
      expect(btn().querySelector(MUTED_PATH)).toBeTruthy();

      dispose();
      expect(scope.subscribers.size).toBe(0);
    } finally {
      delete w.__WORKFORT_SOUNDS__;
    }
  });
});
