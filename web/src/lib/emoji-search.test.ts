// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from 'vitest';
import { focusEmojiSearch } from './emoji-search';

const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));

// jsdom can't show a popover, so opening the real pickers is tested in compose-toolbar.spec.ts.
describe('focusEmojiSearch', () => {
  afterEach(() => document.body.replaceChildren());

  it('focuses the search of a picker that is only rendered after the popover opened', async () => {
    const popover = document.body.appendChild(document.createElement('div'));
    focusEmojiSearch(popover);
    popover.innerHTML = '<void-emoji-picker><input type="search"></void-emoji-picker>';
    await nextFrame();
    expect(document.activeElement).toBe(popover.querySelector('input'));
  });

  it('leaves the focus alone when the picker closed again before the next frame', async () => {
    document.body.innerHTML = '<textarea></textarea><div></div>';
    const box = document.querySelector('textarea')!;
    box.focus();
    focusEmojiSearch(document.querySelector('div')!);
    await nextFrame();
    expect(document.activeElement).toBe(box);
  });
});
