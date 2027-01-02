// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import type { LinkPreview } from '@workfort/sharkfin-client';
import { Message } from '../../src/components/message';
import { MessageDrawer } from '../../src/components/message-drawer';
import { setImageSize } from '../../src/lib/image-size';
import { setShowLinkPreviews } from '../../src/lib/show-link-previews';

const PREVIEW: LinkPreview = {
  url: 'https://bikes.example/new', siteName: 'Bolt Bikes', title: 'The new city bike', description: 'Light and quiet.',
  themeColor: '#ff5a00', cardType: 'large', imageUrl: 'https://chat.example/image', imageWidth: 1200, imageHeight: 630,
  imageAlt: 'A bike', iconUrl: 'https://chat.example/icon',
};
type State = { linkPreviews?: LinkPreview[]; linkPreviewsPending?: boolean; linkPreviewsRemoved?: boolean };

const disposers: (() => void)[] = [];
function show(initial: State, more: object = {}) {
  const [state, setState] = createSignal<State>(initial);
  const el = document.createElement('div');
  disposers.push(
    render(
      () => (
        <Message
          messageId={7} channel="general" from="alice" body="look" sentAt="2027-01-01T09:00:00Z" currentUsername="alice"
          linkPreviews={state().linkPreviews} linkPreviewsPending={state().linkPreviewsPending}
          linkPreviewsRemoved={state().linkPreviewsRemoved} {...more}
        />
      ),
      el,
    ),
  );
  flush();
  return { el, set: (s: State) => (setState(s), flush()), card: () => el.querySelector<HTMLElement>('void-link-preview') };
}

beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  for (const dispose of disposers.splice(0)) dispose();
  setShowLinkPreviews(true);
  setImageSize('medium');
  flush();
  vi.useRealTimers();
});

describe('link preview cards', () => {
  it('shows picture, site, title and text, tinted without a style attribute in the markup', () => {
    const card = show({ linkPreviews: [PREVIEW] }).card()!;
    const img = card.querySelector(':scope > img')!;
    expect(['src', 'alt', 'width', 'height'].map((a) => img.getAttribute(a))).toEqual([PREVIEW.imageUrl, 'A bike', '1200', '630']);
    expect(card.querySelector('void-link-preview-site')!.textContent).toBe('Bolt Bikes');
    expect(card.querySelector('void-link-preview-site img')!.getAttribute('alt')).toBe('');
    const link = card.querySelector('void-link-preview-title a')!;
    expect(['href', 'target', 'rel'].map((a) => link.getAttribute(a))).toEqual([PREVIEW.url, '_blank', 'noopener noreferrer']);
    expect(card.querySelector('void-link-preview-description')!.textContent).toBe('Light and quiet.');
    expect(card.style.getPropertyValue('--void-link-preview-tint')).toBe('#ff5a00');
  });

  it('leaves out what is missing', () => {
    const card = show({ linkPreviews: [{ url: PREVIEW.url, title: 'Only a title', cardType: 'text', imageUrl: 'x' }] }).card()!;
    expect(card.querySelector('img, void-link-preview-site, void-link-preview-description')).toBeNull();
    expect(card.style.getPropertyValue('--void-link-preview-tint')).toBe('');
  });

  it('follows the image size, but is always small for a small picture', () => {
    const { el } = show({ linkPreviews: [PREVIEW, { ...PREVIEW, cardType: 'compact' }] });
    for (const [size, expected] of [['small', 'sm'], ['medium', 'md'], ['large', 'lg']] as const) {
      setImageSize(size);
      flush();
      expect([...el.querySelectorAll('void-link-preview')].map((c) => c.getAttribute('size'))).toEqual([expected, 'sm']);
    }
  });

  it('drops a picture or icon that does not load', () => {
    const card = show({ linkPreviews: [PREVIEW] }).card()!;
    for (const img of card.querySelectorAll('img')) img.dispatchEvent(new Event('error'));
    flush();
    expect(card.querySelector('img')).toBeNull();
    expect(card.querySelector('void-link-preview-site')!.textContent).toBe('Bolt Bikes');
  });

  it('shows the loading card only after half a second, and nothing when nothing came', () => {
    const { set, card } = show({ linkPreviewsPending: true });
    vi.advanceTimersByTime(499);
    flush();
    expect(card()).toBeNull();
    vi.advanceTimersByTime(1);
    flush();
    expect(card()!.hasAttribute('loading')).toBe(true);
    set({});
    expect(card()).toBeNull();
  });

  it('never shows the loading card when the previews come fast', () => {
    const { el, set, card } = show({ linkPreviewsPending: true });
    vi.advanceTimersByTime(400);
    set({ linkPreviews: [PREVIEW] });
    expect(card()!.hasAttribute('loading')).toBe(false);
    vi.advanceTimersByTime(1000);
    flush();
    expect(el.querySelectorAll('void-link-preview')).toHaveLength(1);
  });

  it('hides cards and loading cards at once when they are turned off', () => {
    const ready = show({ linkPreviews: [PREVIEW] });
    const pending = show({ linkPreviewsPending: true });
    vi.advanceTimersByTime(600);
    flush();
    expect(pending.card()).not.toBeNull();
    setShowLinkPreviews(false);
    flush();
    expect([ready.card(), pending.card()]).toEqual([null, null]);
    setShowLinkPreviews(true);
    flush();
    expect(ready.card()).not.toBeNull();
  });
});

describe('Remove preview', () => {
  const own = { from: 'alice', onRemovePreviews: () => {} };
  const CASES: [string, State, object, boolean][] = [
    ['own message with a preview', { linkPreviews: [PREVIEW] }, own, true],
    ['own message while it loads', { linkPreviewsPending: true }, own, true],
    ['own message without links', {}, own, false],
    ['own message after the removal', { linkPreviewsRemoved: true, linkPreviews: [PREVIEW] }, own, false],
    ["someone else's message", { linkPreviews: [PREVIEW] }, { ...own, from: 'bob' }, false],
  ];

  it.each(CASES)('in the menu: %s', (_name, state, more, offered) => {
    const remove = vi.fn();
    const { el } = show(state, { ...more, onRemovePreviews: remove });
    el.querySelector('.sf-msg')!.dispatchEvent(new Event('pointerenter'));
    flush();
    el.querySelector('.sf-msg__reply-popover')!.dispatchEvent(new CustomEvent('void-open'));
    flush();
    const item = el.querySelector('void-menu-item[value="remove-previews"]');
    expect(item?.textContent).toBe(offered ? 'Remove preview' : undefined);
    if (!offered) return;
    el.querySelector('void-menu')!.dispatchEvent(new CustomEvent('void-select', { detail: { value: 'remove-previews' } }));
    expect(remove).toHaveBeenCalledWith(7);
  });

  it.each(CASES)('in the drawer for fingers: %s', (_name, state, more, offered) => {
    const remove = vi.fn();
    const close = vi.fn();
    const el = document.createElement('div');
    const message = { id: 7, body: 'look', sentAt: '2027-01-01T09:00:00Z', from: 'alice', ...more, ...state };
    disposers.push(render(() => <MessageDrawer open message={message} currentUsername="alice" onRemovePreviews={remove} onClose={close} />, el));
    flush();
    const item = [...el.querySelectorAll('.sf-msg-drawer__action')].find((b) => b.textContent === 'Remove preview');
    expect(Boolean(item)).toBe(offered);
    if (!offered) return;
    item!.dispatchEvent(new CustomEvent('void-click'));
    expect(remove).toHaveBeenCalledWith(7);
    expect(close).toHaveBeenCalled();
  });
});
