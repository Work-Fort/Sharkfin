// SPDX-License-Identifier: Apache-2.0
import { Show, createMemo, createSignal, untrack } from 'solid-js';
import type { CustomMediaAsset, ReactionSelector } from '@workfort/sharkfin-client';
import type { CustomMediaCatalog, CustomMediaStore } from '../stores/custom-media';
import { voidEvents } from '../lib/void-events';

type EmojiEntries = HTMLElementTagNameMap['void-emoji-picker']['custom'];

/**
 * The catalog as Voidable's pickers take it, with a section per team. The ID is what they give back: names change, and
 * the fort and each team may have one of the same name. Those say whose they are.
 */
export function pickerEntries(
  assets: readonly CustomMediaAsset[],
  teamName: CustomMediaStore['teamName'] = () => undefined,
): EmojiEntries {
  const uses = new Map<string, number>();
  for (const a of assets) uses.set(a.name, (uses.get(a.name) ?? 0) + 1);
  return assets.flatMap((a) => {
    if (!a.mediaUrl) return [];
    const team = a.scope === 'team' ? (teamName(a) ?? 'Team') : undefined;
    return [
      {
        value: a.id,
        label: uses.get(a.name)! > 1 ? `${a.name} (${team ?? 'Fort'})` : a.name,
        keywords: [a.altText],
        src: a.mediaUrl,
        ...(a.stillUrl ? { still: a.stillUrl } : {}),
        ...(team ? { category: team } : {}),
      },
    ];
  });
}

export type PickedReaction = { emoji: string } | { asset: CustomMediaAsset };

/** What to react with for a choice in the picker. */
export const pickedSelector = (picked: PickedReaction): ReactionSelector =>
  'asset' in picked ? { customEmojiId: picked.asset.id } : picked.emoji;

interface EmojiPickerProps {
  /** The catalog. Without it, or without the right to use it, there are only standard emojis. */
  customMedia?: CustomMediaStore;
  quick?: string[];
  size?: 'sm' | 'md' | 'lg';
  class?: string;
  onSelect: (picked: PickedReaction) => void;
}

function EmojiPickerView(props: EmojiPickerProps & { catalog?: CustomMediaCatalog }) {
  const entries = createMemo(() => pickerEntries(props.catalog?.assets() ?? [], props.customMedia?.teamName));
  return (
    <void-emoji-picker
      class={props.class}
      size={props.size}
      prop:quick={props.quick ?? []}
      manual={props.catalog ? true : undefined}
      prop:custom={entries()}
      ref={voidEvents('void-emoji-picker', {
        'void-select': (e) => {
          const value = e.detail?.value;
          if (!value) return;
          const asset = props.catalog?.find(value);
          props.onSelect(asset ? { asset } : { emoji: value });
        },
        'void-input': (e) => props.catalog?.search(e.detail.value),
        'void-load-more': () => void props.catalog?.loadMore(),
      })}
    />
  );
}

function CustomEmojiPicker(props: EmojiPickerProps & { customMedia: CustomMediaStore }) {
  const catalog = untrack(() => props.customMedia).createCatalog({ kind: () => 'emoji' });
  return <EmojiPickerView {...props} catalog={catalog} />;
}

/** The emoji picker, with the custom emojis for those who may use them. */
export function EmojiPicker(props: EmojiPickerProps) {
  return (
    <Show when={props.customMedia?.canUse() ? props.customMedia : undefined} fallback={<EmojiPickerView {...props} />}>
      {(store) => <CustomEmojiPicker {...props} customMedia={store()} />}
    </Show>
  );
}

function StickerPicker(props: { customMedia: CustomMediaStore; onSelect: (sticker: CustomMediaAsset) => void }) {
  const catalog = untrack(() => props.customMedia).createCatalog({ kind: () => 'sticker' });
  // Unset until the first answer: the picker would say that there are none.
  const entries = createMemo(() => (catalog.answered() ? pickerEntries(catalog.assets(), props.customMedia.teamName) : undefined));
  return (
    <void-sticker-picker
      size="sm"
      columns={4}
      manual
      prop:stickers={entries()}
      ref={voidEvents('void-sticker-picker', {
        'void-select': (e) => {
          const sticker = catalog.find(e.detail.value);
          if (sticker) props.onSelect(sticker);
        },
        'void-input': (e) => catalog.search(e.detail.value),
        'void-load-more': () => void catalog.loadMore(),
      })}
    >
      <void-sticker-picker-empty>
        <span class="sf-muted">No stickers yet.</span>
      </void-sticker-picker-empty>
    </void-sticker-picker>
  );
}

/** What the message box offers: emojis, and stickers in a tab beside them for those who may use them. */
export function ComposePicker(props: {
  customMedia?: CustomMediaStore;
  onEmoji: (picked: PickedReaction) => void;
  onSticker?: (sticker: CustomMediaAsset) => void;
}) {
  const [tab, setTab] = createSignal('emoji');
  // In Scope the elements are the host's, and an older one has no sticker picker.
  const stickers = () =>
    props.onSticker && props.customMedia?.canUse() && customElements.get('void-sticker-picker') ? props.customMedia : undefined;
  const emojis = () => <EmojiPicker size="sm" customMedia={props.customMedia} onSelect={props.onEmoji} />;
  return (
    <Show when={stickers()} fallback={emojis()}>
      {(store) => (
        <void-tabs
          class="sf-compose-picker"
          value={tab()}
          ref={voidEvents('void-tabs', {
            'void-change': (e) => {
              // void-change bubbles: the pickers have tabs of their own.
              if (e.target === e.currentTarget) setTab(e.detail.value);
            },
          })}
        >
          <void-tabs-list>
            <void-tabs-trigger value="emoji">Emojis</void-tabs-trigger>
            <void-tabs-trigger value="sticker">Stickers</void-tabs-trigger>
          </void-tabs-list>
          <void-tabs-content value="emoji">{emojis()}</void-tabs-content>
          <void-tabs-content value="sticker">
            <Show when={tab() === 'sticker'}>
              <StickerPicker customMedia={store()} onSelect={(s) => props.onSticker?.(s)} />
            </Show>
          </void-tabs-content>
        </void-tabs>
      )}
    </Show>
  );
}
