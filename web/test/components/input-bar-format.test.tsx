// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeAll, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import { flush as solidFlush } from 'solid-js';
import '@voidable/ui';
import { InputBar } from '../../src/components/input-bar';
import { loadDraft, resetDrafts } from '../../src/lib/drafts';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  disposers.push(() => container.remove());
  disposers.push(render(component, container));
  return container;
}

async function settle(el: any) {
  await el?.updateComplete;
  await Promise.resolve();
  await el?.updateComplete;
}

async function setDraft(compose: any, value: string, start: number, end = start) {
  await settle(compose);
  const textarea = compose.querySelector('textarea') as HTMLTextAreaElement;
  textarea.focus();
  textarea.value = value;
  textarea.dispatchEvent(new InputEvent('input', { bubbles: true, data: value.slice(-1) }));
  textarea.setSelectionRange(start, end);
  await settle(compose);
  return textarea;
}

describe('InputBar formatting toolbar', () => {
  beforeAll(() => {
    if (!HTMLElement.prototype.showPopover) HTMLElement.prototype.showPopover = function () {};
    if (!HTMLElement.prototype.hidePopover) HTMLElement.prototype.hidePopover = function () {};
    if (!HTMLElement.prototype.scrollIntoView) HTMLElement.prototype.scrollIntoView = function () {};
    if (!globalThis.ResizeObserver) {
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any;
    }
  });

  afterEach(() => {
    while (disposers.length > 0) disposers.pop()?.();
    resetDrafts();
  });

  const formatToggle = (el: HTMLElement) =>
    el.querySelector('void-compose-input-actions button[aria-label="Toggle formatting toolbar"]') as HTMLButtonElement;
  const toolbarBand = (el: HTMLElement) => el.querySelector('void-compose-input > void-compose-input-toolbar') as HTMLElement;
  const tool = (el: HTMLElement, label: string) =>
    el.querySelector(`void-toolbar[label="Formatting"] [aria-label="${label}"]`) as HTMLElement;
  const clickTool = (el: HTMLElement, label: string) =>
    tool(el, label).dispatchEvent(new CustomEvent('void-click', { bubbles: true, composed: true }));

  it('closed: puts an Aa toggle between the attach button and Send, with the toolbar band hidden', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const actions = el.querySelector('void-compose-input-actions')!;
    const aa = formatToggle(el);
    expect(aa).toBeTruthy();
    expect(aa.type).toBe('button');
    expect(aa.textContent?.trim()).toBe('Aa');
    expect(aa.getAttribute('aria-expanded')).toBe('false');
    expect(aa.getAttribute('aria-pressed')).toBe('false');
    const order = Array.from(actions.querySelectorAll('button, void-button')).map((b) => b.getAttribute('aria-label'));
    expect(order.indexOf('Toggle formatting toolbar')).toBeLessThan(order.indexOf('Send message'));
    expect(toolbarBand(el)).toBeTruthy();
    expect(toolbarBand(el).hidden).toBe(true);
  });

  it('keeps the composer focused when Aa is pressed', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const down = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
    formatToggle(el).dispatchEvent(down);
    expect(down.defaultPrevented).toBe(true);
  });

  it('open: shows a Formatting toolbar of three groups split by vertical dividers', () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    formatToggle(el).click();
    const aa = formatToggle(el);
    expect(aa.getAttribute('aria-expanded')).toBe('true');
    expect(aa.getAttribute('aria-pressed')).toBe('true');
    expect(aa.classList.contains('sf-format-btn--active')).toBe(true);
    expect(toolbarBand(el).hidden).toBe(false);

    const bar = el.querySelector('void-compose-input-toolbar > void-toolbar') as HTMLElement;
    expect(bar.getAttribute('label')).toBe('Formatting');
    expect(bar.getAttribute('orientation')).toBe('horizontal');
    const children = Array.from(bar.children).map((c) =>
      c.tagName.toLowerCase() === 'void-divider' ? '|' : c.getAttribute('aria-label') ?? c.tagName.toLowerCase(),
    );
    expect(children).toEqual(['Bold', 'Italic', 'Strikethrough', '|', 'Link', 'Bulleted list', 'Code', '|', 'void-popover']);
    expect(bar.querySelector('void-popover [aria-label="Emoji"]')).toBeTruthy();
    for (const d of bar.querySelectorAll('void-divider')) expect(d.getAttribute('orientation')).toBe('vertical');

    for (const label of ['Bold', 'Italic', 'Strikethrough', 'Link', 'Bulleted list', 'Code']) {
      const down = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
      tool(el, label).dispatchEvent(down);
      expect(down.defaultPrevented).toBe(true);
    }

    formatToggle(el).click();
    expect(toolbarBand(el).hidden).toBe(true);
    expect(formatToggle(el).getAttribute('aria-expanded')).toBe('false');
  });

  it('formats the selection through replaceRange and saves the draft', async () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    const replaceRange = vi.spyOn(compose, 'replaceRange');
    formatToggle(el).click();
    const ta = await setDraft(compose, 'say hello now', 4, 9);

    clickTool(el, 'Bold');
    await settle(compose);
    expect(replaceRange).toHaveBeenCalledWith(4, 9, '**hello**', expect.any(String));
    expect(compose.value).toBe('say **hello** now');
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([6, 11]);
    expect(loadDraft('general')).toBe('say **hello** now');

    clickTool(el, 'Bold');
    await settle(compose);
    expect(compose.value).toBe('say hello now');
    expect([ta.selectionStart, ta.selectionEnd]).toEqual([4, 9]);

    clickTool(el, 'Link');
    await settle(compose);
    expect(compose.value).toBe('say [hello](url) now');
    expect(ta.value.slice(ta.selectionStart, ta.selectionEnd)).toBe('url');

    await setDraft(compose, 'a\nb', 0, 3);
    clickTool(el, 'Bulleted list');
    await settle(compose);
    expect(compose.value).toBe('- a\n- b');

    await setDraft(compose, 'x', 1);
    clickTool(el, 'Code');
    await settle(compose);
    expect(compose.value).toBe('x``');
    expect(ta.selectionStart).toBe(2);

    clickTool(el, 'Italic');
    clickTool(el, 'Strikethrough');
    await settle(compose);
    expect(compose.value).toBe('x`*~~~~*`');
  });

  it('applies Ctrl/Cmd+B, Ctrl/Cmd+I, Ctrl/Cmd+Shift+X and Ctrl/Cmd+Shift+U, and leaves Ctrl/Cmd+K alone', async () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    const ta = await setDraft(compose, 'hi there', 3, 8);
    const press = (key: string, mods: KeyboardEventInit = {}) => {
      const ev = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, composed: true, ...mods });
      ta.dispatchEvent(ev);
      return ev;
    };

    expect(press('b', { ctrlKey: true }).defaultPrevented).toBe(true);
    await settle(compose);
    expect(compose.value).toBe('hi **there**');

    expect(press('i', { metaKey: true }).defaultPrevented).toBe(true);
    await settle(compose);
    expect(compose.value).toBe('hi ***there***');

    expect(press('X', { ctrlKey: true, shiftKey: true }).defaultPrevented).toBe(true);
    await settle(compose);
    expect(compose.value).toBe('hi ***~~there~~***');

    expect(press('U', { ctrlKey: true, shiftKey: true }).defaultPrevented).toBe(true);
    await settle(compose);
    expect(compose.value).toBe('hi ***~~[there](url)~~***');

    const k = press('k', { ctrlKey: true });
    expect(k.defaultPrevented).toBe(false);
    expect(press('b', { ctrlKey: true, altKey: true }).defaultPrevented).toBe(false);
    expect(press('b', { ctrlKey: true, isComposing: true } as KeyboardEventInit).defaultPrevented).toBe(false);
  });

  it('inserts a picked emoji at the caret', async () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    formatToggle(el).click();
    const ta = await setDraft(compose, 'ab', 1);
    const popover = el.querySelector('void-toolbar void-popover') as HTMLElement;
    expect(popover.hasAttribute('close-on-select')).toBe(true);
    popover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
    solidFlush();
    const picker = popover.querySelector('void-emoji-picker') as HTMLElement;
    expect(picker).toBeTruthy();
    picker.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: '🎉' } }));
    await settle(compose);
    expect(compose.value).toBe('a🎉b');
    expect(ta.selectionStart).toBe(1 + '🎉'.length);
    expect(loadDraft('general')).toBe('a🎉b');
  });

  it('closes an open emoji picker when Aa closes the bar', async () => {
    const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
    const compose = el.querySelector('void-compose-input') as any;
    formatToggle(el).click();
    await setDraft(compose, 'ab', 1);
    const popover = el.querySelector('void-toolbar void-popover') as any;
    popover.open = true;
    popover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
    solidFlush();
    await settle(popover);
    expect(popover.querySelector('void-emoji-picker')).toBeTruthy();

    formatToggle(el).click();
    solidFlush();
    await settle(popover);
    expect(toolbarBand(el).hidden).toBe(true);
    expect(popover.open).toBe(false);
    expect(popover.querySelector('void-emoji-picker')).toBeNull();

    // Opening the bar again does not bring the picker back.
    formatToggle(el).click();
    solidFlush();
    await settle(popover);
    expect(popover.open).toBe(false);
    expect(popover.querySelector('void-emoji-picker')).toBeNull();
    expect(compose.value).toBe('ab');
  });

  it('has no dictation mic in the formatting toolbar or the actions, even with a WorkFortVoice bridge', () => {
    (window as { WorkFortVoice?: unknown }).WorkFortVoice = {
      available: () => true,
      getStatus: () => ({ state: 'listening' }),
      subscribe: () => () => {},
      toggle: vi.fn(),
    };
    try {
      const el = renderInto(() => <InputBar channel="general" onSend={() => {}} />);
      expect(el.querySelector('.sf-voice-btn')).toBeNull();
      formatToggle(el).click();
      expect(el.querySelector('void-toolbar[label="Formatting"] .sf-voice-btn')).toBeNull();
      expect(el.querySelector('[aria-label*="dictation" i]')).toBeNull();
    } finally {
      delete (window as { WorkFortVoice?: unknown }).WorkFortVoice;
    }
  });
});
