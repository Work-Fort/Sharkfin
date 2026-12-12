// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'solid-js/web';
import type { Channel, User } from '@workfort/sharkfin-client';
import { createSignal } from 'solid-js';
import { InputBar } from '../../src/components/input-bar';
import { resetDrafts } from '../../src/lib/drafts';
import type { DictationStatus } from '../../src/lib/voice';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('InputBar', () => {
  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  it('renders void-compose-input with placeholder and explicit submit action button', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    expect(compose).toBeTruthy();
    expect(compose.placeholder ?? compose.getAttribute('placeholder')).toBe('Message #general');
    const actions = compose.querySelector('void-compose-input-actions');
    expect(actions).toBeTruthy();
    const submitBtn = actions?.querySelector('void-button[type="submit"]') as any;
    expect(submitBtn).toBeTruthy();
    expect(submitBtn.textContent?.trim()).toBe('Send');
    expect(submitBtn.color ?? submitBtn.getAttribute('color')).toBe('success');
  });

  it('wraps in sf-input div', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    expect(el.querySelector('.sf-input')).toBeTruthy();
    expect(el.querySelector('.sf-input void-compose-input')).toBeTruthy();
  });

  it('calls onSend when void-submit event fires', () => {
    const onSend = vi.fn();
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement;

    compose.dispatchEvent(new CustomEvent('void-submit', {
      bubbles: true,
      detail: { value: 'hello world' },
    }));

    expect(onSend).toHaveBeenCalledWith('hello world');
  });

  it('shows filtered @mention user list and completes on Enter or click without sending', () => {
    const onSend = vi.fn();
    const users: User[] = [
      { username: 'bob', online: true, type: 'user' },
      { username: 'alice', online: true, type: 'user' },
      { username: 'agent-ops', online: false, type: 'agent' },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} users={users} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };

    compose.value = 'hey @';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @' } }));
    expect(el.querySelector('.sf-autocomplete')).toBeTruthy();
    // 3 users + @all option
    expect(el.querySelectorAll('.sf-autocomplete void-list-item')).toHaveLength(4);

    // Typing @al matches alice and @all, keeping alice first so Enter never accidentally picks @all.
    compose.value = 'hey @al';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @al' } }));
    const items = el.querySelectorAll('.sf-autocomplete void-list-item');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain('alice');
    expect(items[1].textContent).toContain('all');

    // Pressing Enter completes @alice instead of @all or submitting message.
    const sfInput = el.querySelector('.sf-input')!;
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));

    expect(onSend).not.toHaveBeenCalled();
    expect(compose.value).toBe('hey @alice ');
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();
  });

  it('ranks @all first on exact @all query and omits @all in DMs', () => {
    const onSend = vi.fn();
    const users: User[] = [
      { username: 'allen', online: true, type: 'user' },
      { username: 'bob', online: true, type: 'user' },
    ];
    const chEl = renderInto(() => <InputBar channel="general" onSend={onSend} users={users} />);
    const chCompose = chEl.querySelector('void-compose-input') as HTMLElement & { value?: string };
    chCompose.value = 'ping @all';
    chCompose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'ping @all' } }));
    const chItems = chEl.querySelectorAll('.sf-autocomplete void-list-item');
    expect(chItems).toHaveLength(2);
    expect(chItems[0].textContent).toContain('all');
    expect(chItems[1].textContent).toContain('allen');

    chEl.querySelector('.sf-input')!.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }),
    );
    expect(onSend).not.toHaveBeenCalled();
    expect(chCompose.value).toBe('ping @all ');

    const dmEl = renderInto(() => <InputBar channel="dm_alice_bob" isDM onSend={onSend} users={users} />);
    const dmCompose = dmEl.querySelector('void-compose-input') as HTMLElement & { value?: string };
    dmCompose.value = 'ping @';
    dmCompose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'ping @' } }));
    const dmItems = Array.from(dmEl.querySelectorAll('.sf-autocomplete void-list-item'));
    expect(dmItems).toHaveLength(2);
    expect(dmItems.some((item) => item.textContent?.includes('Notify everyone in channel'))).toBe(false);
  });

  it('shows filtered #channel list, navigates with ArrowDown, completes on Tab, and dismisses with Escape', () => {
    const onSend = vi.fn();
    const channels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'engineering', public: true, member: true },
      { name: 'alerts', public: true, member: false },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} channels={channels} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };
    const sfInput = el.querySelector('.sf-input')!;

    compose.value = 'see #';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #' } }));
    expect(el.querySelectorAll('.sf-autocomplete void-list-item')).toHaveLength(3);

    // Filter down to engineering & general via 'en'
    compose.value = 'see #en';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #en' } }));
    const filtered = el.querySelectorAll('.sf-autocomplete void-list-item');
    expect(filtered).toHaveLength(2);
    expect(filtered[0].textContent).toContain('engineering');
    expect(filtered[1].textContent).toContain('general');

    // ArrowDown highlights second item ('general'), Tab inserts it
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true }));
    expect(compose.value).toBe('see #general ');
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();

    // Opening again and pressing Escape dismisses popup
    compose.value = 'see #general and #';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #general and #' } }));
    expect(el.querySelector('.sf-autocomplete')).toBeTruthy();

    sfInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(el.querySelector('.sf-autocomplete')).toBeFalsy();
  });

  it('disables Enter-to-send keybinding on primary touch devices while keeping Send button submission', () => {
    const origMatchMedia = window.matchMedia;
    const restore = () => {
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: origMatchMedia,
      });
      delete (window as any).WorkFortAndroid;
    };

    try {
      // Desktop / fine pointer: keys override is unset
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: (q: string) => ({
          matches: q.includes('pointer: fine'),
          media: q,
          addEventListener: () => {},
          removeEventListener: () => {},
        }),
      });
      const desktopEl = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      const desktopCompose = desktopEl.querySelector('void-compose-input') as any;
      expect(desktopCompose.getAttribute('keys')).toBeNull();
      expect(desktopCompose.getAttribute('enterkeyhint')).toBeNull();

      // Mobile / coarse pointer: keys='{"send":[]}' disables Enter submit so Enter inserts a newline
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: (q: string) => ({
          matches: q.includes('pointer: coarse'),
          media: q,
          addEventListener: () => {},
          removeEventListener: () => {},
        }),
      });
      const onSend = vi.fn();
      const touchEl = renderInto(() => <InputBar channel="general" onSend={onSend} />);
      const touchCompose = touchEl.querySelector('void-compose-input') as any;
      expect(touchCompose.getAttribute('keys')).toBe('{"send":[]}');
      expect(touchCompose.enterkeyhint ?? touchCompose.getAttribute('enterkeyhint')).toBe('enter');

      touchCompose.dispatchEvent(new CustomEvent('void-submit', {
        bubbles: true,
        detail: { value: 'line 1\nline 2' },
      }));
      expect(onSend).toHaveBeenCalledWith('line 1\nline 2');

      // Also falls back to touch mode when Scope Android bridge is present without fine pointer
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: (q: string) => ({
          matches: false,
          media: q,
          addEventListener: () => {},
          removeEventListener: () => {},
        }),
      });
      (window as any).WorkFortAndroid = { is24HourFormat: () => false };
      const androidEl = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      const androidCompose = androidEl.querySelector('void-compose-input') as HTMLElement;
      expect(androidCompose.getAttribute('keys')).toBe('{"send":[]}');
    } finally {
      restore();
    }
  });

  it('omits WorkFortVoice button and data-wf-voice when WorkFortVoice is absent or unavailable', () => {
    delete (window as { WorkFortVoice?: unknown }).WorkFortVoice;
    const el1 = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    expect(el1.querySelector('.sf-voice-btn')).toBeFalsy();
    expect(el1.querySelector('.sf-input')?.getAttribute('data-wf-voice')).toBeNull();
    expect(el1.querySelector('void-compose-input')?.getAttribute('data-wf-voice')).toBeNull();

    (window as { WorkFortVoice?: unknown }).WorkFortVoice = {
      available: () => false,
      getStatus: () => null,
      subscribe: () => () => {},
      toggle: () => {},
    };
    try {
      const el2 = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      expect(el2.querySelector('.sf-voice-btn')).toBeFalsy();
      expect(el2.querySelector('.sf-input')?.getAttribute('data-wf-voice')).toBeNull();
    } finally {
      delete (window as { WorkFortVoice?: unknown }).WorkFortVoice;
    }
  });

  it('renders inline WorkFortVoice mic button, tracks live status, and targets compose element', () => {
    let listener: ((status: DictationStatus) => void) | null = null;
    const unsubscribe = vi.fn();
    const toggle = vi.fn();
    const cancel = vi.fn();
    const baseStatus: DictationStatus = {
      state: 'idle',
      model: 'tiny.en',
      models: ['tiny.en', 'base.en'],
      modelReady: true,
      progress: 0,
      elapsedMs: 0,
      level: 0,
      error: null,
      permissionGranted: true,
    };

    (window as { WorkFortVoice?: unknown }).WorkFortVoice = {
      available: () => true,
      getStatus: () => baseStatus,
      subscribe: (cb: (status: DictationStatus) => void) => {
        listener = cb;
        return unsubscribe;
      },
      toggle,
      cancel,
    };

    try {
      const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      const sfInput = el.querySelector('.sf-input') as HTMLElement;
      const compose = el.querySelector('void-compose-input') as HTMLElement;
      const actions = compose.querySelector('void-compose-input-actions') as HTMLElement;
      const btn = actions?.querySelector('.sf-voice-btn') as HTMLButtonElement;

      expect(sfInput.getAttribute('data-wf-voice')).toBe('custom');
      expect(actions).toBeTruthy();
      expect(compose.getAttribute('data-wf-voice')).toBe('custom');
      expect(btn).toBeTruthy();
      expect(btn.tagName.toLowerCase()).toBe('button');
      expect(btn.getAttribute('aria-pressed')).toBe('false');
      expect(el.querySelector('.sf-voice-status')).toBeFalsy();

      // Clicking mic calls toggle({ target: composeEl }) without overriding onResult.
      btn.click();
      expect(toggle).toHaveBeenCalledTimes(1);
      const toggleArg = toggle.mock.calls[0][0];
      expect(toggleArg.target).toBe(compose);
      expect(toggleArg.onResult).toBeUndefined();

      // Downloading state disables button and displays progress.
      listener?.({ ...baseStatus, state: 'downloading', modelReady: false, progress: 42 });
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Downloading voice model… 42%');

      // Loading state keeps button busy.
      listener?.({ ...baseStatus, state: 'loading', modelReady: false });
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Loading voice model…');

      // Listening state re-enables stop toggle, marks aria-pressed, shows elapsed time & cancel.
      listener?.({ ...baseStatus, state: 'listening', elapsedMs: 5200, level: 0.7 });
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(false);
      expect(btn.getAttribute('aria-pressed')).toBe('true');
      expect(btn.getAttribute('aria-label')).toBe('Stop dictation');
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Listening · 0:05');

      const cancelBtn = Array.from(el.querySelectorAll('.sf-voice-status void-button')).find((b) =>
        b.textContent?.includes('Cancel'),
      ) as HTMLElement;
      expect(cancelBtn).toBeTruthy();
      cancelBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(cancel).toHaveBeenCalledTimes(1);

      // Transcribing state disables button.
      listener?.({ ...baseStatus, state: 'transcribing' });
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Transcribing…');

      // Error state shows message and re-enables retry.
      listener?.({ ...baseStatus, state: 'error', error: 'Microphone denied' });
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(false);
      expect(el.querySelector('.sf-voice-status--error')?.textContent).toContain('Microphone denied');

      // Returning to idle hides status strip.
      listener?.(baseStatus);
      expect(el.querySelector('.sf-voice-status')).toBeFalsy();

      // Cleanup unsubscribes.
      disposers.pop()?.();
      expect(unsubscribe).toHaveBeenCalledTimes(1);
    } finally {
      delete (window as { WorkFortVoice?: unknown }).WorkFortVoice;
    }
  });

  it('preserves unsent drafts per channel, clears on submit, and supports displayTarget', async () => {
    resetDrafts();
    const [ch, setCh] = createSignal('general');
    const [target, setTarget] = createSignal('#general');
    const onSend = vi.fn();

    const el = renderInto(() => (
      <InputBar channel={ch()} displayTarget={target()} onSend={onSend} />
    ));
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string; placeholder?: string };
    expect(compose.placeholder ?? compose.getAttribute('placeholder')).toBe('Message #general');

    compose.dispatchEvent(new CustomEvent('void-input', { detail: { value: 'draft for general' }, bubbles: true }));

    setCh('dm_alice_bob');
    setTarget('@bob');
    await Promise.resolve();
    expect(compose.placeholder ?? compose.getAttribute('placeholder')).toBe('Message @bob');
    expect(compose.value).toBe('');

    compose.dispatchEvent(new CustomEvent('void-input', { detail: { value: 'hey bob' }, bubbles: true }));
    setCh('general');
    setTarget('#general');
    await Promise.resolve();
    expect(compose.value).toBe('draft for general');

    compose.dispatchEvent(new CustomEvent('void-submit', { detail: { value: 'draft for general' }, bubbles: true }));
    expect(onSend).toHaveBeenCalledWith('draft for general');

    setCh('dm_alice_bob');
    setTarget('@bob');
    await Promise.resolve();
    expect(compose.value).toBe('hey bob');

    setCh('general');
    setTarget('#general');
    await Promise.resolve();
    expect(compose.value).toBe('');
  });
});
