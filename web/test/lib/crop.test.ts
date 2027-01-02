import { describe, expect, it } from 'vitest';
import { CENTERED, CIRCLE, clampCrop, cropSquare, drawnSize, zoomTo } from '../../src/lib/crop';

const wide = { width: 900, height: 600 };

describe('cropping a picture', () => {
  it('starts with the largest square in the middle', () => {
    const size = drawnSize(wide, 1);
    expect(size.height).toBeCloseTo(CIRCLE);
    expect(size.width).toBeCloseTo(CIRCLE * 1.5);
    const square = cropSquare(wide, CENTERED);
    expect(square.x).toBeCloseTo(150);
    expect(square.y).toBeCloseTo(0);
    expect(square.side).toBeCloseTo(600);
  });

  it('never leaves the picture, however far it is moved', () => {
    for (const zoom of [1, 2.5, 4]) {
      for (const [x, y] of [[9, 9], [-9, -9]] as const) {
        const s = cropSquare(wide, clampCrop(wide, { zoom, x, y }));
        expect(s.x).toBeGreaterThanOrEqual(-1e-6);
        expect(s.y).toBeGreaterThanOrEqual(-1e-6);
        expect(s.x + s.side).toBeLessThanOrEqual(900 + 1e-6);
        expect(s.y + s.side).toBeLessThanOrEqual(600 + 1e-6);
      }
    }
  });

  it('keeps what is in the middle when it zooms, within its limits', () => {
    const middle = (c: Parameters<typeof cropSquare>[1]) => {
      const s = cropSquare(wide, c);
      return [s.x + s.side / 2, s.y + s.side / 2];
    };
    const from = clampCrop(wide, { zoom: 2, x: 0.1, y: -0.2 });
    const to = zoomTo(wide, from, 3);
    middle(to).forEach((v, i) => expect(v).toBeCloseTo(middle(from)[i]!));
    expect(zoomTo(wide, from, 99).zoom).toBe(4);
    expect(zoomTo(wide, from, 0).zoom).toBe(1);
  });
});
