// SPDX-License-Identifier: Apache-2.0
// A message's videos in its gallery, and what the player's fullscreen does on a desktop and on a phone.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Attachment } from '@workfort/sharkfin-client';
import { MessageAttachments, type RefreshLink } from '../../src/components/attachments';
import { flushPromises } from '../helpers';

const disposers: Array<() => void> = [];
afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
  vi.restoreAllMocks();
  delete (window as { WorkFortAndroid?: unknown }).WorkFortAndroid;
  delete (window as { matchMedia?: unknown }).matchMedia;
  delete (document as { fullscreenElement?: unknown }).fullscreenElement;
});

const later = (ms: number) => new Date(Date.now() + ms).toISOString();
const file = (over: Partial<Attachment> = {}): Attachment => ({
  id: 'a1',
  filename: 'cat.png',
  contentType: 'image/png',
  sizeBytes: 10,
  width: 40,
  height: 30,
  inline: true,
  url: 'http://h/media/a1?n=0',
  urlExpiresAt: later(600_000),
  ...over,
});
const VIDEO = () => file({ id: 'v', filename: 'phone clip.mp4', contentType: 'video/mp4', width: 1080, height: 1920, url: 'http://h/media/v?n=0' });
const AUDIO = () => file({ id: 's', filename: 'voice.mp3', contentType: 'audio/mpeg', width: undefined, height: undefined });

function links(): ReturnType<typeof vi.fn<RefreshLink>> {
  let n = 0;
  return vi.fn<RefreshLink>(async (id, disposition) => ({
    url: `http://h/media/${id}?disp=${disposition}&n=${++n}`,
    urlExpiresAt: later(600_000 + n * 1000),
  }));
}

function setup(attachments: Attachment[], refreshLink = links()) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const dispose = render(
    () => (
      <MessageAttachments
        attachments={attachments}
        group="message-1"
        refreshLink={refreshLink}
        sender={{ name: 'helper', type: 'agent', sentAt: new Date().toISOString() }}
        caption="Look at **this**"
      />
    ),
    container,
  );
  disposers.push(() => {
    dispose();
    container.remove();
  });
  const inline = () => container.querySelector<HTMLVideoElement>('.sf-media-player > void-player > video')!;
  const lightbox = () => container.querySelector<HTMLElement & { open: boolean }>('.sf-media-player void-lightbox')!;
  const big = () => container.querySelector<HTMLVideoElement>('void-lightbox-content.sf-video-lightbox video');
  return { el: container, inline, lightbox, big, refreshLink };
}

/** Gives a media element a playback position and state jsdom doesn't have, and records play() and pause(). */
function fake(media: HTMLMediaElement, time: number, paused: boolean) {
  const state = { time, paused };
  Object.defineProperty(media, 'currentTime', { configurable: true, get: () => state.time, set: (t: number) => (state.time = t) });
  Object.defineProperty(media, 'paused', { configurable: true, get: () => state.paused });
  const play = vi.fn(() => {
    state.paused = false;
    return Promise.resolve();
  });
  const pause = vi.fn(() => {
    state.paused = true;
  });
  Object.assign(media, { play, pause });
  return { state, play, pause };
}

const show = (lb: Element, reason = 'trigger') => lb.dispatchEvent(new CustomEvent('void-show', { detail: { reason } }));
const hide = (lb: Element, reason = 'browse') => lb.dispatchEvent(new CustomEvent('void-hide', { detail: { reason } }));

function phone(how: 'android' | 'touch'): void {
  if (how === 'android') (window as { WorkFortAndroid?: unknown }).WorkFortAndroid = {};
  else
    window.matchMedia = ((q: string) => ({ matches: q === '(hover: none) and (pointer: coarse)', media: q })) as unknown as typeof window.matchMedia;
}

describe('videos in the message gallery', () => {
  it('fetches a download link for a video with the pictures once the gallery opens', async () => {
    const { el, refreshLink } = setup([file(), VIDEO()]);
    await flushPromises();
    el.querySelector('void-image')!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    await flushPromises();
    await flushPromises();
    expect(refreshLink.mock.calls.filter(([, d]) => d === 'attachment').map(([id]) => id).sort()).toEqual(['a1', 'v']);
    expect(el.querySelector('.sf-media-player void-lightbox')!.getAttribute('download-src')).toMatch(/\/media\/v\?disp=attachment/);
  });

  it('puts Expand before Download under a video, as View is under a document, and only under a video', () => {
    const { el, lightbox } = setup([VIDEO(), AUDIO()]);
    const [video, audio] = [...el.querySelectorAll('.sf-media-player__meta')];
    const buttons = [...video!.querySelectorAll('void-button')];
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(['Expand', 'Download']);
    expect(buttons[0]!.getAttribute('aria-label')).toBe('Expand phone clip.mp4');
    for (const b of buttons) {
      expect(b.getAttribute('size')).toBe('sm');
      expect(b.getAttribute('variant')).toBe('outline');
    }
    expect(buttons[0]!.parentElement!.localName).toBe('void-lightbox-trigger');
    // One group, as a document's View and Download.
    expect(buttons[0]!.closest('.sf-media-player__actions')).toBe(buttons[1]!.parentElement);
    const lb = lightbox();
    expect(lb.getAttribute('lightbox-group')).toBe('message-1');
    expect(lb.getAttribute('label')).toBe('phone clip.mp4');
    expect(lb.getAttribute('data-attachment')).toBe('v');
    expect(lb.querySelector('void-lightbox-header .sf-viewer-header__file')!.textContent).toBe('phone clip.mp4');
    expect(lb.querySelector('void-lightbox-caption')!.textContent).toBe('Look at this');
    expect(lb.querySelector('void-lightbox-caption .sf-viewer-caption__text strong')!.textContent).toBe('this');
    expect([...audio!.querySelectorAll('void-button')].map((b) => b.textContent?.trim())).toEqual(['Download']);
  });

  it('mounts the large player only while its slide is shown', () => {
    vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {});
    const { lightbox, big } = setup([VIDEO()]);
    expect(big()).toBeNull();
    show(lightbox());
    expect(big()).not.toBeNull();
    expect(big()!.getAttribute('src')).toBe('http://h/media/v?n=0');
    expect(big()!.hasAttribute('playsinline')).toBe(true);
    hide(lightbox());
    expect(big()).toBeNull();
    show(lightbox(), 'browse');
    expect(big()).not.toBeNull();
    lightbox().dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    expect(big()).toBeNull();
  });

  it('carries the playback position into the gallery and back', async () => {
    const { inline, lightbox, big } = setup([VIDEO()]);
    const small = fake(inline(), 12.5, false);
    show(lightbox());
    expect(small.pause).toHaveBeenCalled();
    const large = fake(big()!, 0, true);
    big()!.dispatchEvent(new Event('loadedmetadata'));
    await flushPromises();
    expect(large.state.time).toBe(12.5);
    expect(large.play).toHaveBeenCalled();

    large.state.time = 31;
    hide(lightbox(), 'escape');
    expect(large.pause).toHaveBeenCalled();
    // The inline player gets its src back, and goes there once it can seek.
    inline().dispatchEvent(new Event('loadedmetadata'));
    expect(small.state.time).toBe(31);
    expect(big()).toBeNull();
    // Paused when it went in, paused when it comes back.
    expect(small.play).not.toHaveBeenCalled();
  });

  it("doesn't start a paused video in the gallery", async () => {
    const { inline, lightbox, big } = setup([VIDEO()]);
    fake(inline(), 4, true);
    show(lightbox());
    const large = fake(big()!, 0, true);
    big()!.dispatchEvent(new Event('loadedmetadata'));
    await flushPromises();
    expect(large.state.time).toBe(4);
    expect(large.play).not.toHaveBeenCalled();
  });
});

describe('fullscreen on a desktop', () => {
  it("turns off the player's own fullscreen and download, inline and in the gallery", () => {
    const { inline, lightbox, big, el } = setup([VIDEO(), AUDIO()]);
    expect(inline().getAttribute('controlslist')).toBe('nodownload nofullscreen');
    expect(el.querySelector('audio')!.getAttribute('controlslist')).toBe('nodownload');
    show(lightbox());
    expect(big()!.getAttribute('controlslist')).toBe('nodownload nofullscreen');
  });

  for (const event of ['webkitbeginfullscreen', 'fullscreenchange', 'webkitfullscreenchange']) {
    it(`leaves fullscreen and opens the gallery instead (${event})`, () => {
      const { inline, lightbox } = setup([VIDEO()]);
      const video = inline();
      const exitVideo = vi.fn();
      Object.assign(video, { webkitExitFullscreen: exitVideo });
      const exitDocument = vi.fn(() => Promise.resolve());
      Object.assign(document, { exitFullscreen: exitDocument });
      Object.defineProperty(document, 'fullscreenElement', { configurable: true, get: () => video });
      video.dispatchEvent(new Event(event));
      expect(exitVideo.mock.calls.length + exitDocument.mock.calls.length).toBeGreaterThan(0);
      expect(lightbox().open).toBe(true);
      delete (document as { exitFullscreen?: unknown }).exitFullscreen;
    });
  }

  it('ignores leaving fullscreen', () => {
    const { inline, lightbox } = setup([VIDEO()]);
    Object.defineProperty(document, 'fullscreenElement', { configurable: true, get: () => null });
    inline().dispatchEvent(new Event('fullscreenchange'));
    expect(lightbox().open).toBeFalsy();
  });

  it('leaves fullscreen started in the gallery, and stays in the gallery', () => {
    const { lightbox, big } = setup([VIDEO()]);
    show(lightbox());
    const exitVideo = vi.fn();
    Object.assign(big()!, { webkitExitFullscreen: exitVideo });
    big()!.dispatchEvent(new Event('webkitbeginfullscreen'));
    expect(exitVideo).toHaveBeenCalled();
    expect(big()).not.toBeNull();
  });
});

describe('fullscreen on a phone', () => {
  for (const how of ['android', 'touch'] as const) {
    it(`keeps the player's own fullscreen, inline and in the gallery (${how})`, () => {
      phone(how);
      const { inline, lightbox, big } = setup([VIDEO()]);
      expect(inline().getAttribute('controlslist')).toBe('nodownload');
      const exitVideo = vi.fn();
      Object.assign(inline(), { webkitExitFullscreen: exitVideo });
      inline().dispatchEvent(new Event('webkitbeginfullscreen'));
      expect(exitVideo).not.toHaveBeenCalled();
      expect(lightbox().open).toBeFalsy();
      // Still in the gallery, with Expand.
      expect(el(lightbox()).textContent).toContain('Expand');
      show(lightbox());
      expect(big()!.getAttribute('controlslist')).toBe('nodownload');
      const exitBig = vi.fn();
      Object.assign(big()!, { webkitExitFullscreen: exitBig });
      big()!.dispatchEvent(new Event('webkitbeginfullscreen'));
      expect(exitBig).not.toHaveBeenCalled();
    });
  }
});

const el = (lb: Element) => lb.querySelector('void-lightbox-trigger')!;
