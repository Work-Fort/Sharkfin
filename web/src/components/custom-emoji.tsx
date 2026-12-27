// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal } from 'solid-js';
import type { CustomPicture } from '../lib/custom-media';
import { domEvent } from '../lib/void-events';

/** The picture of an asset; under reduced motion its first frame. */
function Picture(props: { picture: CustomPicture; class: string; onFailed: () => void }) {
  return (
    <picture class={props.class}>
      <Show when={props.picture.stillUrl}>
        {(still) => <source media="(prefers-reduced-motion: reduce)" srcset={still()} />}
      </Show>
      <img
        src={props.picture.mediaUrl}
        alt={props.picture.altText || `:${props.picture.name}:`}
        title={`:${props.picture.name}:`}
        width={props.picture.width || undefined}
        height={props.picture.height || undefined}
        loading="lazy"
        decoding="async"
        draggable="false"
        ref={domEvent('error', () => props.onFailed())}
      />
    </picture>
  );
}

function CustomPictureView(props: {
  picture?: CustomPicture;
  /** The name when it was used, for one that has no picture to show. */
  fallbackName?: string;
  kind: 'emoji' | 'sticker';
}) {
  const [failed, setFailed] = createSignal(false);
  createEffect(
    () => props.picture?.mediaUrl,
    () => void setFailed(false),
    { defer: true },
  );
  const name = () => props.picture?.name || props.fallbackName;
  const hidden = () => props.picture?.redacted || !name();
  return (
    <Show
      when={!hidden()}
      fallback={
        <span class={`sf-custom-${props.kind} sf-custom-${props.kind}--hidden`} role="img" aria-label={`Custom ${props.kind} you can't see`}>
          <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.35" aria-hidden="true">
            <rect x="2" y="2" width="12" height="12" rx="3" stroke-dasharray="2.5 2" />
          </svg>
        </span>
      }
    >
      <Show when={props.picture?.mediaUrl && !failed()} fallback={<span class="sf-custom-name">:{name()}:</span>}>
        <Picture picture={props.picture!} class={`sf-custom-${props.kind}`} onFailed={() => setFailed(true)} />
      </Show>
    </Show>
  );
}

/** A custom emoji in a line of text, a reaction or a list. Its name when it was retired, a blank when it is hidden. */
export function CustomEmoji(props: { picture?: CustomPicture; fallbackName?: string }) {
  return <CustomPictureView picture={props.picture} fallbackName={props.fallbackName} kind="emoji" />;
}

/** A sticker sent as a message. */
export function Sticker(props: { picture: CustomPicture; fallbackName?: string }) {
  return <CustomPictureView picture={props.picture} fallbackName={props.fallbackName} kind="sticker" />;
}
