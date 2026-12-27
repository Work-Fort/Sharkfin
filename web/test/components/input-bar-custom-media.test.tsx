// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { CustomMediaAsset } from '@workfort/sharkfin-client';
import { InputBar } from '../../src/components/input-bar';
import { loadDraft, loadDraftEmojis, resetDrafts, restoreDraft } from '../../src/lib/drafts';

const asset = (id: string, name: string, kind: 'emoji' | 'sticker' = 'emoji'): CustomMediaAsset => ({
  id, kind, name, altText: name, mediaUrl: `/${id}`, animated: false, width: 64, height: 64, bytes: 1, retired: false, createdAt: '',
});
const ASSETS = [asset('cm_1', 'party'), asset('cm_2', 'ship', 'sticker')];
const store = (use = true) =>
  ({
    canUse: () => use,
    createCatalog: ({ kind }: { kind: () => string }) => ({
      assets: () => ASSETS.filter((a) => a.kind === kind()),
      answered: () => true,
      find: (id: string) => ASSETS.find((a) => a.id === id),
      search: vi.fn(),
      loadMore: vi.fn(),
    }),
  }) as never;

let dispose: (() => void) | undefined;
let el: HTMLElement;
const settle = async () => {
  for (let i = 0; i < 3; i++) await new Promise((r) => setTimeout(r, 5));
  flush();
};
const box = () => el.querySelector('void-compose-input textarea') as HTMLTextAreaElement;

async function show(props: Partial<Parameters<typeof InputBar>[0]> = {}) {
  const onSend = vi.fn();
  const onSendSticker = vi.fn();
  el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => <InputBar channel="ops" onSend={onSend} onSendSticker={onSendSticker} customMedia={store()} {...props} />,
    el,
  );
  await settle();
  return { onSend, onSendSticker };
}
async function openPicker() {
  el.querySelector('.sf-format-emoji')!.dispatchEvent(new CustomEvent('void-open', { bubbles: false }));
  await settle();
}
const pick = async (picker: string, value: string) => {
  el.querySelector(picker)!.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value } }));
  await settle();
};
async function type(value: string, inputType = 'insertText') {
  box().value = value;
  box().setSelectionRange(value.length, value.length);
  box().dispatchEvent(new InputEvent('input', { bubbles: true, inputType }));
  await settle();
}
async function submit() {
  const compose = el.querySelector('void-compose-input') as HTMLElement & { value: string };
  compose.dispatchEvent(new CustomEvent('void-submit', { detail: { value: compose.value }, cancelable: true }));
  await settle();
}

describe('custom emojis and stickers in the message box', () => {
  beforeAll(() => {
    HTMLElement.prototype.showPopover ??= function () {};
    HTMLElement.prototype.hidePopover ??= function () {};
    HTMLElement.prototype.scrollIntoView ??= function () {};
    globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never;
    globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never;
  });
  afterEach(() => {
    dispose?.();
    el.remove();
    resetDrafts();
  });

  it('keeps what is typed in the search of the picker out of the draft', async () => {
    await show();
    await type('hello');
    await openPicker();
    el.querySelector('void-emoji-picker')!.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'star' } }));
    await settle();
    expect(loadDraft('ops')).toBe('hello');
    expect(box().value).toBe('hello');
  });

  it('sends a picked emoji with its place in code points, and typed names as text', async () => {
    const { onSend } = await show();
    await type('🎉 ');
    await openPicker();
    await pick('void-emoji-picker', 'cm_1');
    expect(box().value).toBe('🎉 :party:');
    await type('🎉 :party: and :party:');
    await submit();
    expect(onSend).toHaveBeenCalledExactlyOnceWith('🎉 :party: and :party:', {
      customEmojiSpans: [{ start: 2, end: 9, assetId: 'cm_1' }],
    });
    // The next message starts without them.
    await type(':party:');
    await submit();
    expect(onSend).toHaveBeenLastCalledWith(':party:');
  });

  it('forgets one whose text was changed, and has it again after an undo', async () => {
    const { onSend } = await show();
    await openPicker();
    await pick('void-emoji-picker', 'cm_1');
    await type(':part');
    await type(':party:');
    await submit();
    expect(onSend).toHaveBeenLastCalledWith(':party:');

    await type('');
    await openPicker();
    await pick('void-emoji-picker', 'cm_1');
    await type('');
    await type(':party:', 'historyUndo');
    await submit();
    expect(onSend).toHaveBeenLastCalledWith(':party:', { customEmojiSpans: [{ start: 0, end: 7, assetId: 'cm_1' }] });
  });

  it('puts them back with the text of a message that could not be sent', async () => {
    const { onSend } = await show();
    restoreDraft('ops', '🎉 :party:', [{ start: 2, end: 9, assetId: 'cm_1' }]);
    await settle();
    expect(loadDraftEmojis('ops', '🎉 :party:')).toHaveLength(1);
    await submit();
    expect(onSend).toHaveBeenCalledWith('🎉 :party:', { customEmojiSpans: [{ start: 2, end: 9, assetId: 'cm_1' }] });
  });

  it('sends a sticker by itself and keeps the text', async () => {
    const { onSend, onSendSticker } = await show();
    await type('later');
    await openPicker();
    expect([...el.querySelectorAll('.sf-compose-picker > void-tabs-list void-tabs-trigger')].map((t) => t.textContent)).toEqual(['Emojis', 'Stickers']);
    el.querySelector('.sf-compose-picker')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'sticker' } }));
    await settle();
    await pick('void-sticker-picker', 'cm_2');
    expect(onSendSticker).toHaveBeenCalledExactlyOnceWith(ASSETS[1]);
    expect(onSend).not.toHaveBeenCalled();
    expect(box().value).toBe('later');
  });

  it('has the standard emojis alone for those who may not use custom ones', async () => {
    await show({ customMedia: store(false) });
    await openPicker();
    expect(el.querySelector('.sf-compose-picker')).toBeNull();
    expect(el.querySelector('void-emoji-picker')).toBeTruthy();
  });
});
