// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import type { Channel, Handle, User } from '@workfort/sharkfin-client';
import { createSignal, flush } from 'solid-js';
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
    expect(compose.classList.contains('sf-compose')).toBe(true);
    expect(Boolean(compose.inline) || compose.hasAttribute('inline')).toBe(true);
    expect(String(compose.rows ?? compose.getAttribute('rows'))).toBe('1');
    expect(String(compose.maxRows ?? compose.getAttribute('max-rows'))).toBe('5');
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

  it('shows filtered @mention user list in void-compose-input-suggestions and completes via void-select / replaceRange', () => {
    const onSend = vi.fn();
    const users: User[] = [
      { username: 'bob', online: true, type: 'user' },
      { username: 'alice', online: true, type: 'user' },
      { username: 'agent-ops', online: false, type: 'agent' },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} users={users} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & {
      value?: string;
      open?: boolean;
      replaceRange?: (s: number, e: number, t: string, mode?: string) => void;
    };
    const suggestions = compose.querySelector('void-compose-input-suggestions')!;
    expect(suggestions).toBeTruthy();
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);

    compose.value = 'hey @';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @', composing: false } }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(true);
    // 3 users + @all option
    expect(suggestions.querySelectorAll('void-option')).toHaveLength(4);

    // Typing @al matches alice and @all, keeping alice first.
    compose.value = 'hey @al';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @al', composing: false } }));
    const items = suggestions.querySelectorAll('void-option') as NodeListOf<any>;
    expect(items).toHaveLength(2);
    expect(items[0].value ?? items[0].getAttribute('value')).toBe('alice');
    expect(items[1].value ?? items[1].getAttribute('value')).toBe('all');

    // When replaceRange is available (upgraded VoidComposeInput 0.19+), uses undo-preserving replaceRange.
    const replaceRange = vi.fn((start: number, end: number, replacement: string) => {
      const val = compose.value ?? '';
      compose.value = `${val.slice(0, start)}${replacement}${val.slice(end)}`;
    });
    compose.replaceRange = replaceRange;

    compose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'select' } }));
    compose.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'alice', item: items[0] } }));

    expect(onSend).not.toHaveBeenCalled();
    expect(replaceRange).toHaveBeenCalledWith(4, 7, '@alice ', 'end');
    expect(compose.value).toBe('hey @alice ');
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);
  });

  it('offers role handles with their holder in @-autocomplete, ahead of matching agents', () => {
    const users: User[] = [
      { username: 'agent-sharkfin-claude', online: true, type: 'agent' },
      { username: 'bob', online: true, type: 'user' },
    ];
    const handles: Handle[] = [
      { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-claude', holderOnline: true },
      { slug: 'hive', mode: 'exclusive' },
      { slug: 'team', mode: 'broadcast', members: ['bob'] },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} users={users} handles={handles} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & { value?: string };

    compose.value = 'hey @shark';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @shark' } }));
    let items = Array.from(compose.querySelectorAll('void-compose-input-suggestions void-option')) as any[];
    expect(items.map((i) => i.value ?? i.getAttribute('value'))).toEqual(['sharkfin', 'agent-sharkfin-claude']);
    expect(items[0].textContent).toContain('handle');
    expect(items[0].textContent).toContain('→ agent-sharkfin-claude');
    const dot = items[0].querySelector('void-status-dot') as any;
    expect(dot.status ?? dot.getAttribute('status')).toBe('online');

    // Unheld handles say so; broadcast groups are offered as groups, not as handles.
    compose.value = 'hey @hi';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @hi' } }));
    items = Array.from(compose.querySelectorAll('void-compose-input-suggestions void-option')) as any[];
    expect(items.map((i) => i.value ?? i.getAttribute('value'))).toEqual(['hive']);
    expect(items[0].textContent).toContain('unheld');
    compose.value = 'hey @team';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'hey @team' } }));
    items = Array.from(compose.querySelectorAll('void-compose-input-suggestions void-option')) as any[];
    expect(items.map((i) => i.value ?? i.getAttribute('value'))).toEqual(['team']);
    expect(items[0].textContent).toContain('group');
    expect(items[0].textContent).toContain('Notify 1 member');
    expect(items[0].textContent).not.toContain('unheld');
  });

  it('ranks @all first on exact @all query and omits @all in DMs', () => {
    const onSend = vi.fn();
    const users: User[] = [
      { username: 'allen', online: true, type: 'user' },
      { username: 'bob', online: true, type: 'user' },
    ];
    const chEl = renderInto(() => <InputBar channel="general" onSend={onSend} users={users} />);
    const chCompose = chEl.querySelector('void-compose-input') as HTMLElement & { value?: string; open?: boolean };
    chCompose.value = 'ping @all';
    chCompose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'ping @all' } }));
    const chItems = chCompose.querySelectorAll('void-compose-input-suggestions void-option') as NodeListOf<any>;
    expect(chItems).toHaveLength(2);
    expect(chItems[0].value ?? chItems[0].getAttribute('value')).toBe('all');
    expect(chItems[1].value ?? chItems[1].getAttribute('value')).toBe('allen');

    // Fallback when replaceRange is unavailable updates value directly.
    chCompose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'select' } }));
    chCompose.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'all', item: chItems[0] } }));
    expect(onSend).not.toHaveBeenCalled();
    expect(chCompose.value).toBe('ping @all ');
    expect(Boolean(chCompose.open) || chCompose.hasAttribute('open')).toBe(false);

    const dmEl = renderInto(() => <InputBar channel="dm_alice_bob" isDM onSend={onSend} users={users} />);
    const dmCompose = dmEl.querySelector('void-compose-input') as HTMLElement & { value?: string };
    dmCompose.value = 'ping @';
    dmCompose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'ping @' } }));
    const dmItems = Array.from(dmCompose.querySelectorAll('void-compose-input-suggestions void-option'));
    expect(dmItems).toHaveLength(2);
    expect(dmItems.some((item) => item.textContent?.includes('Notify everyone in channel'))).toBe(false);
  });

  it('filters #channel list, updates on void-selection-change, ignores IME composing, and dismisses on void-close', () => {
    const onSend = vi.fn();
    const channels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'engineering', public: true, member: true },
      { name: 'alerts', public: true, member: false },
    ];
    const el = renderInto(() => <InputBar channel="general" onSend={onSend} channels={channels} />);
    const compose = el.querySelector('void-compose-input') as HTMLElement & {
      value?: string;
      open?: boolean;
      selectionStart?: number;
    };
    const suggestions = compose.querySelector('void-compose-input-suggestions')!;

    // During IME composition, composing: true should not open autocomplete prematurely.
    compose.value = 'see #en';
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #en', composing: true } }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);

    // Moving selection/caret emits void-selection-change and opens matching suggestions.
    compose.selectionStart = 7;
    compose.dispatchEvent(new CustomEvent('void-selection-change', {
      bubbles: true,
      detail: { selectionStart: 7, selectionEnd: 7 },
    }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(true);
    const filtered = suggestions.querySelectorAll('void-option') as NodeListOf<any>;
    expect(filtered).toHaveLength(2);
    expect(filtered[0].value ?? filtered[0].getAttribute('value')).toBe('engineering');
    expect(filtered[1].value ?? filtered[1].getAttribute('value')).toBe('general');

    // Escape closes via void-close(reason: 'escape') and keeps same trigger position dismissed.
    compose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'escape' } }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);

    compose.value = 'see #eng';
    compose.selectionStart = 8;
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #eng', composing: false } }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);

    // Completing on a fresh trigger position opens and completes properly.
    compose.value = 'see #general and #gen';
    compose.selectionStart = 21;
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'see #general and #gen', composing: false } }));
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(true);

    compose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'select' } }));
    compose.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'general' } }));
    expect(compose.value).toBe('see #general and #general ');
    expect(Boolean(compose.open) || compose.hasAttribute('open')).toBe(false);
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
      expect(String(desktopCompose.maxRows ?? desktopCompose.getAttribute('max-rows'))).toBe('5');

      // Mobile / coarse pointer: keys='{"send":[]}' disables Enter submit so Enter inserts a newline, max-rows=3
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
      expect(String(touchCompose.maxRows ?? touchCompose.getAttribute('max-rows'))).toBe('3');

      touchCompose.dispatchEvent(new CustomEvent('void-submit', {
        bubbles: true,
        detail: { value: 'line 1\nline 2' },
      }));
      expect(onSend).toHaveBeenCalledWith('line 1\nline 2');

      // Narrow desktop viewport (<= 640px) also caps max-rows at 3 while keeping desktop Enter-to-send.
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: (q: string) => ({
          matches: q.includes('pointer: fine') || q.includes('max-width: 640px'),
          media: q,
          addEventListener: () => {},
          removeEventListener: () => {},
        }),
      });
      const narrowEl = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      const narrowCompose = narrowEl.querySelector('void-compose-input') as any;
      expect(narrowCompose.getAttribute('keys')).toBeNull();
      expect(String(narrowCompose.maxRows ?? narrowCompose.getAttribute('max-rows'))).toBe('3');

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
      const androidCompose = androidEl.querySelector('void-compose-input') as any;
      expect(androidCompose.getAttribute('keys')).toBe('{"send":[]}');
      expect(String(androidCompose.maxRows ?? androidCompose.getAttribute('max-rows'))).toBe('3');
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

  it('keeps the idle WorkFortVoice mic in the formatting toolbar, shows active dictation inline, tracks live status, and targets compose element', () => {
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
      // Idle: the mic is tucked into the (closed) formatting toolbar; active dictation shows it inline too.
      const barMic = compose.querySelector('void-toolbar .sf-voice-btn') as HTMLButtonElement;
      expect(actions.querySelector('.sf-voice-btn')).toBeNull();
      let btn = barMic;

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
      flush();
      btn = (actions.querySelector('.sf-voice-btn') as HTMLButtonElement) ?? barMic;
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Downloading voice model… 42%');

      // Loading state keeps button busy.
      listener?.({ ...baseStatus, state: 'loading', modelReady: false });
      flush();
      btn = (actions.querySelector('.sf-voice-btn') as HTMLButtonElement) ?? barMic;
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Loading voice model…');

      // Listening state re-enables stop toggle, marks aria-pressed, shows elapsed time & cancel.
      listener?.({ ...baseStatus, state: 'listening', elapsedMs: 5200, level: 0.7 });
      flush();
      btn = actions.querySelector('.sf-voice-btn') as HTMLButtonElement;
      expect(btn).toBeTruthy();
      btn = (actions.querySelector('.sf-voice-btn') as HTMLButtonElement) ?? barMic;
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
      flush();
      btn = (actions.querySelector('.sf-voice-btn') as HTMLButtonElement) ?? barMic;
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(true);
      expect(el.querySelector('.sf-voice-status')?.textContent).toContain('Transcribing…');

      // Error state shows message and re-enables retry.
      listener?.({ ...baseStatus, state: 'error', error: 'Microphone denied' });
      flush();
      btn = (actions.querySelector('.sf-voice-btn') as HTMLButtonElement) ?? barMic;
      expect(Boolean(btn.disabled) || btn.hasAttribute('disabled')).toBe(false);
      expect(el.querySelector('.sf-voice-status--error')?.textContent).toContain('Microphone denied');

      // Returning to idle hides status strip.
      listener?.(baseStatus);
      flush();
      expect(el.querySelector('.sf-voice-status')).toBeFalsy();
      expect(actions.querySelector('.sf-voice-btn')).toBeNull();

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

  it('inserts message reference at remembered cursor without clearing draft and converts pasted local permalinks', async () => {
    resetDrafts();
    const [insertReq, setInsertReq] = createSignal<{ text: string; seq: number } | null>(null);
    const el = renderInto(() => (
      <InputBar channel="general" insertRequest={insertReq()} onSend={() => {}} />
    ));
    const compose = el.querySelector('void-compose-input') as HTMLElement & {
      value?: string;
      replaceRange?: (s: number, e: number, t: string, m?: string) => void;
    };
    const replaceRange = vi.fn((start: number, end: number, text: string) => {
      const val = compose.value ?? '';
      compose.value = `${val.slice(0, start)}${text}${val.slice(end)}`;
    });
    compose.replaceRange = replaceRange;

    compose.value = 're check this';
    compose.dispatchEvent(new CustomEvent('void-input', { detail: { value: 're check this' }, bubbles: true }));
    compose.dispatchEvent(new CustomEvent('void-selection-change', { detail: { selectionStart: 3, selectionEnd: 3 }, bubbles: true }));

    setInsertReq({ text: '#general#2467', seq: 1 });
    await Promise.resolve();
    expect(compose.value).toBe('re #general#2467 check this');
    expect(replaceRange).toHaveBeenCalledWith(3, 3, '#general#2467 ', 'end');

    // Pasting a same-origin Sharkfin permalink converts it to #channel#seq.
    const sameOriginUrl = `${window.location.origin}/?channel=sharkfin&seq=2469`;
    const localPaste = new Event('paste', { bubbles: true, cancelable: true }) as Event & {
      clipboardData?: { getData: (t: string) => string };
    };
    localPaste.clipboardData = { getData: (t) => (t === 'text/plain' ? sameOriginUrl : '') };
    compose.dispatchEvent(localPaste);
    expect(localPaste.defaultPrevented).toBe(true);
    expect(compose.value).toBe('re #general#2467 #sharkfin#2469 check this');

    // External URLs paste normally without being prevented.
    const extPaste = new Event('paste', { bubbles: true, cancelable: true }) as Event & {
      clipboardData?: { getData: (t: string) => string };
    };
    extPaste.clipboardData = { getData: (t) => (t === 'text/plain' ? 'https://example.com/doc' : '') };
    compose.dispatchEvent(extPaste);
    expect(extPaste.defaultPrevented).toBe(false);
  });

  describe('files', () => {
    const setupFiles = (over: { canUpload?: boolean; blocker?: string; ready?: boolean } = {}) => {
      const [blocker, setBlocker] = createSignal(over.blocker);
      const [ready, setReady] = createSignal(over.ready ?? false);
      const uploads = {
        items: () => [],
        add: vi.fn((_channel: string, files: File[]) => ({
          added: [],
          rejected: files.filter((f) => f.size === 0).map((file) => ({ file, message: 'This file is empty.' })),
        })),
        remove: vi.fn(),
        retry: vi.fn(),
        sendBlocker: blocker,
        canSend: (_: string, body: string) => !blocker() && (body.trim() !== '' || ready()),
      };
      const media = { canUpload: () => over.canUpload ?? true, maxUploadBytes: () => 1024 * 1024 };
      const onSend = vi.fn();
      const el = renderInto(() => (
        <InputBar channel="general" onSend={onSend} uploads={uploads as never} media={media} />
      ));
      const submit = (value: string) => {
        const e = new CustomEvent('void-submit', { bubbles: true, cancelable: true, detail: { value } });
        el.querySelector('void-compose-input')!.dispatchEvent(e);
        return e;
      };
      const zone = el.querySelector('void-dropzone') as any;
      return { el, zone, uploads, onSend, submit, setBlocker, setReady };
    };

    it('has no way in when uploads are off', () => {
      const { el, zone, uploads } = setupFiles({ canUpload: false });
      expect(el.querySelector('[aria-label="Attach files"]')).toBeNull();
      expect(Boolean(zone.disabled) || zone.hasAttribute('disabled')).toBe(true);
      zone.dispatchEvent(new CustomEvent('void-files', { detail: { files: [new File(['x'], 'a.txt')] } }));
      expect(uploads.add).not.toHaveBeenCalled();
      expect(renderInto(() => <InputBar channel="general" onSend={() => {}} />).querySelector('[aria-label="Attach files"]')).toBeNull();
    });

    it('takes any type, and lists what was refused in one drop by reason', () => {
      const { el, zone } = setupFiles();
      expect(zone.accept ?? zone.getAttribute('accept') ?? '').toBe('');
      const big = (name: string) => ({ file: new File(['x'], name), reason: 'size' });
      zone.dispatchEvent(new CustomEvent('void-reject', { detail: { rejected: [...'abcde'].map(big) } }));
      zone.dispatchEvent(new CustomEvent('void-files', { detail: { files: [new File([], 'empty'), new File(['x'], 'ok')] } }));
      const text = el.querySelector('.sf-upload-error')!.textContent;
      expect(text).toContain('a, b, c and 2 more: This file is too large. The limit is 1 MB.');
      expect(text).toContain('empty: This file is empty.');
    });

    it('keeps both refusals of a drop whose events come in one task, before Solid flushes', () => {
      const { el, zone } = setupFiles();
      const big = (name: string) => ({ file: new File(['x'], name), reason: 'size' });
      // The dropzone sends both from its own drop listener: nested dispatches, no flush between them.
      zone.addEventListener('drop', () => {
        zone.dispatchEvent(new CustomEvent('void-reject', { detail: { rejected: [big('a')] } }));
        zone.dispatchEvent(new CustomEvent('void-files', { detail: { files: [new File([], 'empty')] } }));
      });
      zone.dispatchEvent(new Event('drop'));
      const text = el.querySelector('.sf-upload-error')!.textContent;
      expect(text).toContain('a: This file is too large.');
      expect(text).toContain('empty: This file is empty.');
    });

    it('stops listening to its elements once disposed', () => {
      const { el, onSend, uploads, zone } = setupFiles();
      const compose = el.querySelector('void-compose-input')!;
      disposers.pop()!();
      expect(el.querySelector('void-compose-input')).toBeNull();
      // Elements held elsewhere after disposal no longer reach the component.
      compose.dispatchEvent(new CustomEvent('void-submit', { cancelable: true, detail: { value: 'hello' } }));
      zone.dispatchEvent(new CustomEvent('void-files', { detail: { files: [new File(['x'], 'a.txt')] } }));
      expect(onSend).not.toHaveBeenCalled();
      expect(uploads.add).not.toHaveBeenCalled();
    });

    it('allows an empty send only while files are ready', () => {
      const { el, onSend, submit, setReady } = setupFiles();
      const compose = el.querySelector('void-compose-input')!;
      expect(compose.hasAttribute('allow-empty')).toBe(false);
      submit('');
      expect(onSend).not.toHaveBeenCalled();
      setReady(true);
      flush();
      expect(compose.hasAttribute('allow-empty')).toBe(true);
      submit('');
      expect(onSend).toHaveBeenCalledWith('');
      setReady(false);
      flush();
      expect(compose.hasAttribute('allow-empty')).toBe(false);
    });

    it('keeps the text and does not send while a file is not ready', () => {
      const { el, onSend, submit, setBlocker } = setupFiles({ blocker: 'Wait for your files to finish uploading.' });
      const button = el.querySelector('void-button[type="submit"]') as any;
      expect(Boolean(button.disabled) || button.hasAttribute('disabled')).toBe(true);
      expect(button.getAttribute('title') ?? button.title).toContain('Wait for your files');
      expect(submit('hello').defaultPrevented).toBe(true);
      expect(onSend).not.toHaveBeenCalled();
      setBlocker(undefined);
      flush();
      expect(Boolean(button.disabled) || button.hasAttribute('disabled')).toBe(false);
      submit('hello');
      expect(onSend).toHaveBeenCalledWith('hello');
    });
  });
});
