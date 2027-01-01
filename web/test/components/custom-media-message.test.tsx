// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import type { CustomMediaAsset, CustomMediaRef, ReactionGroup } from '@workfort/sharkfin-client';
import { Message } from '../../src/components/message';
import { MessageDrawer } from '../../src/components/message-drawer';
import { MessageInfoDetails } from '../../src/components/message-info-panel';

const SENT = '2026-03-15T09:00:00Z';
const ref = (over: Partial<CustomMediaRef> = {}): CustomMediaRef => ({
  id: 'cm_1', kind: 'emoji', name: 'party', altText: 'Party time', mediaUrl: '/content', stillUrl: '/still',
  animated: true, width: 64, height: 64, retired: false, redacted: false, ...over,
});
const redacted = ref({ id: '', name: '', altText: '', mediaUrl: undefined, stillUrl: undefined, redacted: true });
const retired = ref({ retired: true, mediaUrl: undefined, stillUrl: undefined });

let dispose: (() => void) | undefined;
afterEach(() => dispose?.());
function show(props: Partial<Parameters<typeof Message>[0]>) {
  const el = document.createElement('div');
  dispose = render(() => <Message from="alice" sentAt={SENT} body="" {...props} />, el);
  return el;
}

describe('custom emojis in a message', () => {
  const spans = [{ start: 2, end: 9, assetId: 'cm_1', fallbackName: 'party' }];

  it('draws only what has a span, with the still for reduced motion', () => {
    const el = show({ body: '🎉 :party: and :party:', customEmojiSpans: spans, customEmojis: [ref()] });
    const images = el.querySelectorAll('.sf-msg__text img');
    expect(images).toHaveLength(1);
    expect(images[0]!.getAttribute('src')).toBe('/content');
    expect(images[0]!.getAttribute('alt')).toBe('Party time');
    const still = el.querySelector('.sf-msg__text source')!;
    expect(still.getAttribute('srcset')).toBe('/still');
    expect(still.getAttribute('media')).toBe('(prefers-reduced-motion: reduce)');
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe('🎉  and :party:');
  });

  it('draws inside formatting, and leaves the name with underscores whole', () => {
    const el = show({
      body: '**:my_party_:** _x_',
      customEmojiSpans: [{ start: 2, end: 13, assetId: 'cm_1', fallbackName: 'my_party_' }],
      customEmojis: [ref()],
    });
    expect(el.querySelector('strong img')).toBeTruthy();
    expect(el.querySelector('.sf-msg__text em')!.textContent).toBe('x');
  });

  it('writes the name in code', () => {
    const el = show({ body: '`:party:`', customEmojiSpans: [{ ...spans[0]!, start: 1, end: 8 }], customEmojis: [ref()] });
    expect(el.querySelector('code')!.textContent).toBe(':party:');
  });

  it('writes the name of a retired one and a blank for a hidden one', () => {
    expect(show({ body: '🎉 :party:', customEmojiSpans: spans, customEmojis: [retired] }).querySelector('.sf-msg__text')!.textContent)
      .toBe('🎉 :party:');
    dispose!();
    const el = show({
      body: '🎉 :emoji:',
      customEmojiSpans: [{ start: 2, end: 9, assetId: '', fallbackName: '' }],
      customEmojis: [redacted],
    });
    expect(el.querySelector('[role="img"]')!.getAttribute('aria-label')).toBe("Custom emoji you can't see");
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe('🎉 ');
  });

  it('writes the name when the picture does not load', () => {
    const el = show({ body: '🎉 :party:', customEmojiSpans: spans, customEmojis: [ref()] });
    el.querySelector('.sf-msg__text img')!.dispatchEvent(new Event('error'));
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe('🎉 :party:');
  });
});

describe('a replaced message row', () => {
  const user = { username: 'kazw', online: true, type: 'user' };
  const base = { body: 'Hi @kazw **now** `:party:` :party:' };
  const withEmojis = () => ({
    ...base,
    customEmojiSpans: [
      { start: 18, end: 25, assetId: 'cm_1', fallbackName: 'party' },
      { start: 27, end: 34, assetId: 'cm_1', fallbackName: 'party' },
    ],
    customEmojis: [ref()],
  });
  type Row = Partial<Parameters<typeof Message>[0]>;

  it.each([
    ['plain', (): Row => ({ ...base })],
    ['with custom emojis', (): Row => withEmojis()],
  ])('keeps the text as it is drawn (%s)', (_, make) => {
    const [row, setRow] = createSignal<Row>(make());
    const el = document.createElement('div');
    dispose = render(
      () => (
        <Message
          from="alice"
          sentAt={SENT}
          body={row().body!}
          customEmojiSpans={row().customEmojiSpans}
          customEmojis={row().customEmojis}
          reactions={row().reactions}
          mentions={['kazw']}
          knownUsers={new Set(['kazw'])}
          usersByName={new Map([['kazw', user as never]])}
        />
      ),
      el,
    );
    flush();
    const nodes = () => [...el.querySelectorAll('.sf-msg__text p, .sf-msg__text strong, .sf-msg__text code, .sf-msg__text .sf-mention, .sf-msg__text img')];
    const before = nodes();
    expect(before).toHaveLength(make().customEmojiSpans ? 5 : 4);
    // Everything new, as after a reload of the history, and a reaction.
    setRow({ ...make(), reactions: [{ emoji: '🎉', count: 1, users: ['bob'] }] });
    flush();
    expect(el.querySelectorAll('void-reaction')).toHaveLength(1);
    const after = nodes();
    expect(after).toHaveLength(before.length);
    after.forEach((node, i) => expect(node, node.tagName).toBe(before[i]));
  });

  it('draws changed spans', () => {
    const [row, setRow] = createSignal<Row>(withEmojis());
    const el = document.createElement('div');
    dispose = render(
      () => <Message from="alice" sentAt={SENT} body={row().body!} customEmojiSpans={row().customEmojiSpans} customEmojis={row().customEmojis} />,
      el,
    );
    flush();
    setRow({ ...base });
    flush();
    expect(el.querySelector('.sf-msg__text img')).toBeNull();
    expect(el.querySelector('.sf-msg__text')!.textContent).toContain(':party: :party:');
    setRow(withEmojis());
    flush();
    expect(el.querySelectorAll('.sf-msg__text img')).toHaveLength(1);
    expect(el.querySelector('.sf-msg__text code')!.textContent).toBe(':party:');
  });
});

it('draws a sticker in place of its text, and its name once retired', () => {
  const el = show({ body: ':ship:', sticker: ref({ kind: 'sticker', name: 'ship' }) });
  expect(el.querySelector('.sf-custom-sticker img')!.getAttribute('src')).toBe('/content');
  expect(el.querySelector('.sf-msg__text')).toBeNull();
  dispose!();
  expect(show({ body: ':ship:', sticker: { ...retired, name: 'ship' } }).querySelector('.sf-custom-name')!.textContent).toBe(':ship:');
  dispose!();
  expect(show({ body: ':sticker:', sticker: { ...redacted, kind: 'sticker' } }).querySelector('.sf-custom-sticker--hidden')).toBeTruthy();
});

describe('custom reactions', () => {
  const group = (over: Partial<ReactionGroup>): ReactionGroup => ({
    emoji: ':party:', count: 1, users: ['me'], customEmojiId: 'cm_1', customEmoji: ref(), ...over,
  });
  const toggle = (el: HTMLElement) =>
    el.querySelector('void-reaction')!.dispatchEvent(new CustomEvent('void-change', { cancelable: true }));
  const react = (g: ReactionGroup, onToggleReaction = vi.fn()) => ({
    el: show({ body: 'hi', messageId: 7, reactions: [g], canReact: true, currentUsername: 'me', onToggleReaction }),
    onToggleReaction,
  });

  it('toggles by ID, never by the name', () => {
    const { el, onToggleReaction } = react(group({}));
    expect(el.querySelector('void-reaction img')).toBeTruthy();
    toggle(el);
    expect(onToggleReaction).toHaveBeenCalledExactlyOnceWith(7, { customEmojiId: 'cm_1' });
  });

  it("lets one take back one's own retired emoji, but not join one", () => {
    const own = react(group({ customEmoji: retired }));
    expect(own.el.querySelector('void-reaction')!.textContent).toBe(':party:');
    toggle(own.el);
    expect(own.onToggleReaction).toHaveBeenCalledTimes(1);
    dispose!();
    const other = react(group({ customEmoji: retired, users: ['bob'] }));
    toggle(other.el);
    expect(other.onToggleReaction).not.toHaveBeenCalled();
  });

  it('does nothing for a hidden one, whose text is no emoji', () => {
    const { el, onToggleReaction } = react(group({ emoji: ':emoji:', customEmojiId: undefined, customEmoji: redacted }));
    expect(el.querySelector('void-reaction .sf-custom-emoji--hidden')).toBeTruthy();
    toggle(el);
    expect(onToggleReaction).not.toHaveBeenCalled();
  });

  it('shows the picture in the message info', () => {
    const el = document.createElement('div');
    dispose = render(
      () => <MessageInfoDetails channel="ops" message={{ id: 7, from: 'a', body: 'x', sentAt: SENT, reactions: [group({})] }} />,
      el,
    );
    expect(el.querySelector('.sf-msg-info__emoji img')).toBeTruthy();
  });
});

describe('the reaction picker', () => {
  const asset: CustomMediaAsset = { ...ref(), bytes: 1, createdAt: SENT };
  const store = (use: boolean) =>
    ({
      canUse: () => use,
      createCatalog: () => ({ assets: () => [asset], find: (id: string) => (id === asset.id ? asset : undefined), search: vi.fn(), loadMore: vi.fn() }),
    }) as never;
  function drawer(use: boolean) {
    const el = document.createElement('div');
    const onToggleReaction = vi.fn();
    dispose = render(
      () => (
        <MessageDrawer
          open
          canReact
          channel="ops"
          message={{ id: 7, from: 'a', body: 'x', sentAt: SENT }}
          customMedia={store(use)}
          onToggleReaction={onToggleReaction}
          onClose={() => {}}
        />
      ),
      el,
    );
    flush();
    el.querySelector('.sf-msg-drawer__more')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    flush();
    const picker = el.querySelector('void-emoji-picker') as HTMLElement & { custom?: unknown[] };
    const pick = (value: string) => picker.dispatchEvent(new CustomEvent('void-select', { detail: { value } }));
    return { el, picker, pick, onToggleReaction };
  }

  it('offers custom emojis by ID, and no stickers', () => {
    const { el, picker, pick, onToggleReaction } = drawer(true);
    expect(picker.custom).toEqual([{ value: 'cm_1', label: 'party', keywords: ['Party time'], src: '/content', still: '/still' }]);
    expect(el.querySelector('void-sticker-picker')).toBeNull();
    pick('cm_1');
    pick('🎉');
    expect(onToggleReaction.mock.calls).toEqual([[7, { customEmojiId: 'cm_1' }], [7, '🎉']]);
  });

  it('has only standard emojis for those who may not use custom ones', () => {
    const { picker } = drawer(false);
    expect(picker.custom).toEqual([]);
    expect(picker.hasAttribute('manual')).toBe(false);
  });
});
