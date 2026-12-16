// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';

/** How large images are in messages. chat.css has what each size means. */
export type ImageSize = 'small' | 'medium' | 'large';

const IMAGE_SIZE_KEY = 'sharkfin:image-size';

export const IMAGE_SIZES: ReadonlyArray<{ value: ImageSize; label: string }> = [
  { value: 'small', label: 'Small' },
  { value: 'medium', label: 'Medium' },
  { value: 'large', label: 'Large' },
];

/** Anything unknown, such as a size from another version, means medium. */
export function parseImageSize(raw: unknown): ImageSize {
  return IMAGE_SIZES.find((s) => s.value === raw)?.value ?? 'medium';
}

function readStoredImageSize(): ImageSize {
  try {
    return parseImageSize(localStorage.getItem(IMAGE_SIZE_KEY));
  } catch {
    return 'medium';
  }
}

const [imageSize, setRawImageSize] = createSignal<ImageSize>(readStoredImageSize());

export { imageSize };

/** Sets the size of images on this device, also in its other open windows. */
export function setImageSize(size: ImageSize): void {
  setRawImageSize(size);
  try {
    localStorage.setItem(IMAGE_SIZE_KEY, size);
  } catch {
    // Ignore storage access failures.
  }
}

if (typeof window !== 'undefined') {
  // Sent only to the other windows. Without a key, all of the storage was cleared.
  window.addEventListener('storage', (e) => {
    if (e.key === IMAGE_SIZE_KEY || e.key === null) setRawImageSize(readStoredImageSize());
  });
}
