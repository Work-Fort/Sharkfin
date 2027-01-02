// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { LinkPreview } from '@workfort/sharkfin-client';
import { imageSize, type ImageSize } from '../lib/image-size';
import { samePreviews } from '../lib/link-previews';
import { showLinkPreviews } from '../lib/show-link-previews';
import { domEvent } from '../lib/void-events';

const CARD_SIZES = { small: 'sm', medium: 'md', large: 'lg' } as const satisfies Record<ImageSize, string>;

/** Most links are read faster than this, and then no loading card flashes up. */
export const LOADING_DELAY_MS = 500;

function LinkPreviewCard(props: { preview: LinkPreview }) {
  // Gone rather than broken: WebKit draws a question mark for a picture that doesn't load.
  const [imageFailed, setImageFailed] = createSignal(false);
  const [iconFailed, setIconFailed] = createSignal(false);
  const image = () => (props.preview.cardType !== 'text' && !imageFailed() ? props.preview.imageUrl : undefined);
  const icon = () => (iconFailed() ? undefined : props.preview.iconUrl);
  let card!: HTMLElement;
  // Not a style attribute, which a strict content security policy blocks.
  createEffect(
    () => props.preview.themeColor,
    (color) => {
      if (color) card.style.setProperty('--void-link-preview-tint', color);
      else card.style.removeProperty('--void-link-preview-tint');
    },
  );
  return (
    <void-link-preview
      size={props.preview.cardType === 'compact' ? 'sm' : CARD_SIZES[imageSize()]}
      ref={(el: HTMLElement) => (card = el)}
    >
      <Show when={image()}>
        {(src) => (
          <img
            // Before src: an error can come as soon as that is set.
            ref={domEvent('error', () => setImageFailed(true))}
            src={src()}
            alt={props.preview.imageAlt ?? ''}
            width={props.preview.imageWidth}
            height={props.preview.imageHeight}
          />
        )}
      </Show>
      <Show when={props.preview.siteName || icon()}>
        <void-link-preview-site>
          <Show when={icon()}>{(src) => <img ref={domEvent('error', () => setIconFailed(true))} src={src()} alt="" />}</Show>
          {props.preview.siteName}
        </void-link-preview-site>
      </Show>
      <void-link-preview-title>
        <a href={props.preview.url} target="_blank" rel="noopener noreferrer">
          {props.preview.title}
        </a>
      </void-link-preview-title>
      <Show when={props.preview.description}>
        <void-link-preview-description>{props.preview.description}</void-link-preview-description>
      </Show>
    </void-link-preview>
  );
}

/** The cards of a message's links, or a loading card while they take long. Nothing when the reader turned them off. */
export function LinkPreviews(props: { previews?: LinkPreview[]; pending?: boolean; removed?: boolean }) {
  // By value: a reload gives the same previews as new objects, and a new card would load its picture again.
  const previews = createMemo(() => (showLinkPreviews() && !props.removed ? (props.previews ?? []) : []), { equals: samePreviews });
  const waiting = createMemo(() => Boolean(showLinkPreviews() && props.pending && !props.removed && previews().length === 0));
  const [slow, setSlow] = createSignal(false);
  createEffect(
    () => waiting(),
    (on) => {
      if (!on) return;
      const timer = setTimeout(() => setSlow(true), LOADING_DELAY_MS);
      return () => {
        clearTimeout(timer);
        setSlow(false);
      };
    },
  );
  return (
    <Show when={previews().length > 0 || (waiting() && slow())}>
      <div class="sf-msg__previews">
        <For each={previews()} fallback={<void-link-preview loading />}>
          {(preview) => <LinkPreviewCard preview={preview} />}
        </For>
      </div>
    </Show>
  );
}
