// Color math for rendered contrast checks, modeled on Voidable's browser
// harness. installColorHelpers runs in the page so it can resolve any CSS color
// Chromium computes (oklch(), color-mix(), ...) through a canvas pixel.
import type { Page } from '@playwright/test';

export type RGBA = [number, number, number, number];

export interface ColorHelpers {
  rgba(css: string): RGBA;
  over(top: RGBA, bottom: RGBA): RGBA;
  parentOf(el: Element): Element | null;
  bgOf(el: Element | null): RGBA;
  lum(color: RGBA): number;
  ratio(a: RGBA, b: RGBA): number;
  hex(color: RGBA): string;
}

declare global {
  interface Window {
    __color: ColorHelpers;
  }
}

export async function installColorHelpers(page: Page): Promise<void> {
  await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext('2d', { willReadFrequently: true })!;

    const rgba = (css: string): RGBA => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = '#000';
      ctx.fillStyle = css;
      ctx.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
      return [r, g, b, a / 255];
    };
    const over = (top: RGBA, bottom: RGBA): RGBA => {
      const a = top[3] + bottom[3] * (1 - top[3]);
      if (a === 0) return [0, 0, 0, 0];
      const mix = (i: 0 | 1 | 2) => (top[i] * top[3] + bottom[i] * bottom[3] * (1 - top[3])) / a;
      return [mix(0), mix(1), mix(2), a];
    };
    // The flat-tree parent, so slotted and shadow content find their surface.
    const parentOf = (el: Element): Element | null => {
      if (el.assignedSlot) return el.assignedSlot;
      if (el.parentElement) return el.parentElement;
      const root = el.getRootNode();
      return root instanceof ShadowRoot ? root.host : null;
    };
    // A ::before that fills the element from behind its content: where void-avatar has its color once it shows a status.
    const fillOf = (el: Element): RGBA => {
      const s = getComputedStyle(el, '::before');
      const fills = s.content !== 'none' && s.position === 'absolute' && Number(s.zIndex) < 0 &&
        [s.top, s.right, s.bottom, s.left].every((side) => side === '0px');
      if (!fills) return [0, 0, 0, 0];
      const color = rgba(s.backgroundColor);
      color[3] *= Number(s.opacity);
      return color;
    };
    const bgOf = (el: Element | null): RGBA => {
      let color: RGBA = [0, 0, 0, 0];
      for (let node = el; node && color[3] < 1; node = parentOf(node)) {
        color = over(over(color, fillOf(node)), rgba(getComputedStyle(node).backgroundColor));
      }
      return over(color, [255, 255, 255, 1]);
    };
    const lum = ([r, g, b]: RGBA): number => {
      const channel = (v: number) => {
        const c = v / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
    };
    const ratio = (a: RGBA, b: RGBA): number => {
      const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
      return (hi + 0.05) / (lo + 0.05);
    };
    const hex = ([r, g, b]: RGBA): string =>
      '#' + [r, g, b].map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');

    window.__color = { rgba, over, parentOf, bgOf, lum, ratio, hex };
  });
}
