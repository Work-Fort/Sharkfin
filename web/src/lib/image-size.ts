// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { patchPreferences, readPreferences, watchPreference } from './preferences';

/** How large images are in messages. chat.css has what each size means. */
export type ImageSize = 'small' | 'medium' | 'large';

export const IMAGE_SIZES: ReadonlyArray<{ value: ImageSize; label: string }> = [
  { value: 'small', label: 'Small' },
  { value: 'medium', label: 'Medium' },
  { value: 'large', label: 'Large' },
];

/** Anything unknown, such as a size from another version, means medium. */
export function parseImageSize(raw: unknown): ImageSize {
  return IMAGE_SIZES.find((s) => s.value === raw)?.value ?? 'medium';
}

const [imageSize, setRawImageSize] = createSignal<ImageSize>(parseImageSize(readPreferences().imageSize));

export { imageSize };

/** Sets the size of images, on all the user's devices. */
export function setImageSize(size: ImageSize): void {
  setRawImageSize(size);
  patchPreferences({ imageSize: size });
}

// Changed on another device or in another window.
watchPreference('imageSize', (size) => setRawImageSize(parseImageSize(size)));
