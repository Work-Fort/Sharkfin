// SPDX-License-Identifier: Apache-2.0
// Moving and zooming a picture under a circle. Lengths are parts of the side of the square stage around the circle.

/** The diameter of the circle. */
export const CIRCLE = 0.9;
export const MAX_ZOOM = 4;
/** The side of the square that is saved, in pixels. */
const OUTPUT = 512;

export interface Crop {
  /** 1: the shorter side of the picture is as long as the circle is wide. */
  zoom: number;
  /** From the center of the circle to that of the picture. */
  x: number;
  y: number;
}

interface Size {
  width: number;
  height: number;
}

export const CENTERED: Crop = { zoom: 1, x: 0, y: 0 };

/** How large the picture is drawn. */
export function drawnSize(picture: Size, zoom: number): Size {
  const scale = (CIRCLE * zoom) / Math.min(picture.width, picture.height);
  return { width: picture.width * scale, height: picture.height * scale };
}

/** The nearest crop whose circle is covered by the picture. */
export function clampCrop(picture: Size, crop: Crop): Crop {
  const zoom = Math.min(MAX_ZOOM, Math.max(1, crop.zoom));
  const size = drawnSize(picture, zoom);
  const within = (value: number, side: number) => {
    const room = Math.max(0, (side - CIRCLE) / 2);
    return Math.min(room, Math.max(-room, value));
  };
  return { zoom, x: within(crop.x, size.width), y: within(crop.y, size.height) };
}

/** Zooms around the center of the circle, which keeps what is there. */
export function zoomTo(picture: Size, crop: Crop, zoom: number): Crop {
  const next = Math.min(MAX_ZOOM, Math.max(1, zoom));
  const by = next / crop.zoom;
  return clampCrop(picture, { zoom: next, x: crop.x * by, y: crop.y * by });
}

/** The square of the picture's own pixels around the circle. */
export function cropSquare(picture: Size, crop: Crop): { x: number; y: number; side: number } {
  const shorter = Math.min(picture.width, picture.height);
  const pixels = shorter / (CIRCLE * crop.zoom);
  const side = shorter / crop.zoom;
  return {
    x: picture.width / 2 - crop.x * pixels - side / 2,
    y: picture.height / 2 - crop.y * pixels - side / 2,
    side,
  };
}

/** The square around the circle as a PNG. */
export function cropPicture(img: HTMLImageElement, crop: Crop): Promise<Blob> {
  const { x, y, side } = cropSquare({ width: img.naturalWidth, height: img.naturalHeight }, crop);
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = OUTPUT;
  const ctx = canvas.getContext('2d');
  if (!ctx) return Promise.reject(new Error('The picture could not be saved.'));
  ctx.imageSmoothingQuality = 'high';
  ctx.drawImage(img, x, y, side, side, 0, 0, OUTPUT, OUTPUT);
  return new Promise((resolve, reject) =>
    canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('The picture could not be saved.'))), 'image/png'),
  );
}
