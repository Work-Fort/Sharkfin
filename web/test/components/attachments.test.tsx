// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import '@voidable/ui';
import type { Attachment, Message } from '@workfort/sharkfin-client';
import { MessageAttachments, QuestionImage, QuestionVideo, createQuestionGallery, type RefreshLink } from '../../src/components/attachments';
import { attachmentSummary, sameAttachments, withAttachmentUrls } from '../../src/lib/attachments';
import { UploadTray } from '../../src/components/upload-tray';
import type { UploadItem } from '../../src/stores/uploads';
import { flushPromises } from '../helpers';

const modelPoster = vi.hoisted(() => vi.fn<(file: Blob, filename: string, signal: AbortSignal) => Promise<Blob | null>>());
vi.mock('../../src/lib/model-poster', () => ({ modelPoster }));

const disposers: Array<() => void> = [];
afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
  vi.restoreAllMocks();
});

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const dispose = render(component, container);
  disposers.push(() => {
    dispose();
    container.remove();
  });
  return container;
}

const later = (ms: number) => new Date(Date.now() + ms).toISOString();
const image = (over: Partial<Attachment> = {}): Attachment => ({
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

/** A server that signs a different link each time. */
function links(): ReturnType<typeof vi.fn<RefreshLink>> {
  let n = 0;
  return vi.fn<RefreshLink>(async (id, disposition) => ({
    url: `http://h/media/${id}?disp=${disposition}&n=${++n}`,
    urlExpiresAt: later(600_000 + n * 1000),
  }));
}

function setup(first: Attachment[], refreshLink: RefreshLink = links()) {
  const [attachments, setAttachments] = createSignal(first);
  const el = renderInto(() => (
    <MessageAttachments attachments={attachments()} group="message-1" refreshLink={refreshLink} />
  ));
  const img = () => el.querySelector<HTMLImageElement>('void-image > img')!;
  const fail = async () => {
    img().dispatchEvent(new Event('error'));
    await flushPromises();
    await flushPromises();
  };
  return { el, img, fail, setAttachments, refreshLink: refreshLink as ReturnType<typeof links> };
}

describe('removed files', () => {
  const removal = { removedAt: '2026-12-29T06:00:00Z', reason: 'prune' as const };
  const gone = (over: Partial<Attachment> = {}) =>
    image({ id: 'a2', filename: 'notes.pdf', contentType: 'application/pdf', inline: false, url: undefined, urlExpiresAt: undefined, removal, ...over });

  it('keep their place, with nothing to open, download or share', async () => {
    const look = vi.fn();
    const refreshLink = links();
    const shares = { look, offered: () => true, open: vi.fn() } as never;
    const el = renderInto(() => (
      <MessageAttachments attachments={[image(), gone(), image({ id: 'a3', filename: 'dog.png' })]} group="g" refreshLink={refreshLink} shares={shares} />
    ));
    await flushPromises();
    const files = [...el.querySelector('.sf-msg__files')!.children];
    expect(files).toHaveLength(3);
    expect(files[1]!.textContent).toBe('[attachment removed]');
    expect(files[1]!.getAttribute('title')).toMatch(/^Removed on .*2026/);
    expect(files[1]!.querySelector('a, img, video, void-button, void-file-chip, void-dropdown-menu')).toBeNull();
    el.querySelector('.sf-msg__files')!.dispatchEvent(new Event('pointerover', { bubbles: true }));
    expect(look).toHaveBeenCalledWith(['a1', 'a3']);
    await new Promise((r) => setTimeout(r, 30));
    expect(refreshLink.mock.calls.some(([id]) => id === 'a2')).toBe(false);
  });

  it('take the place of a picture that is on show, whatever links come later', () => {
    const { el, setAttachments } = setup([image()]);
    expect(el.querySelector('void-image')).not.toBeNull();
    const removed = gone({ id: 'a1', filename: 'cat.png', contentType: 'image/png' });
    setAttachments([removed]);
    flush();
    expect(el.querySelector('void-image')).toBeNull();
    expect(el.textContent).toBe('[attachment removed]');
    // A refetched message replaces the one with the file; a link never brings it back.
    expect(sameAttachments([image()], [removed])).toBe(false);
    const list = [{ attachments: [removed] } as Message];
    expect(withAttachmentUrls(list, { a1: { url: 'http://h/x', urlExpiresAt: later(1) } })).toBe(list);
    expect(attachmentSummary([removed])).toBe('[attachment removed]');
  });

  it('show the same inside cards', () => {
    const gallery = createQuestionGallery(() => [], undefined, () => null as never);
    const el = renderInto(() => (
      <>
        <QuestionImage attachment={gone()} group="g" gallery={gallery} />
        <QuestionVideo attachment={gone({ filename: 'cut.mp4' })} group="g" gallery={gallery} />
      </>
    ));
    expect([...el.querySelectorAll('.sf-removed-file')].map((n) => n.textContent)).toEqual([
      '[attachment removed]',
      '[attachment removed]',
    ]);
    expect(el.querySelector('void-image, void-player')).toBeNull();
  });
});

describe('3D models', () => {
  const model = (over: Partial<Attachment> = {}) =>
    image({ id: 'm1', filename: 'part.stl', contentType: 'model/stl', inline: false, width: undefined, height: undefined, ...over });

  const observers: Array<{ options?: IntersectionObserverInit; see: (near: boolean) => void }> = [];
  const fetchFile = vi.fn<typeof fetch>();
  let made = 0;
  let revoked: string[] = [];
  beforeEach(() => {
    observers.length = 0;
    made = 0;
    revoked = [];
    modelPoster.mockReset().mockImplementation(async () => new Blob(['still']));
    fetchFile.mockReset().mockImplementation(async () => new Response(new ArrayBuffer(8)));
    vi.stubGlobal('fetch', fetchFile);
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(cb: (entries: object[]) => void, options?: IntersectionObserverInit) {
          observers.push({ options, see: (isIntersecting) => cb([{ isIntersecting }]) });
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    URL.createObjectURL = () => `blob:${++made}`;
    URL.revokeObjectURL = (url) => void revoked.push(url);
  });
  afterEach(() => vi.unstubAllGlobals());

  it('shows the picture stored beside the file, and no 3D view', async () => {
    const { el, refreshLink } = setup([model()]);
    await flushPromises();
    await new Promise((r) => setTimeout(r));
    flush();
    expect(refreshLink).toHaveBeenCalledWith('m1', 'attachment', { proxy: true });
    const img = el.querySelector<HTMLImageElement>('.sf-model__poster')!;
    expect(img.getAttribute('src')).toMatch(/^http:\/\/h\/media\/m1\/poster\?disp=attachment/);
    expect(el.querySelector('.sf-model__format')!.textContent).toBe('STL');
    expect(document.querySelector('void-model-viewer')).toBeNull();

    // The file itself is left alone.
    expect(fetchFile).not.toHaveBeenCalled();
    expect(modelPoster).not.toHaveBeenCalled();
  });

  describe('without a picture on the server', () => {
    const icon = (el: Element) => el.querySelector('.sf-model__icon');
    const src = (el: Element) => el.querySelector('.sf-model__poster')?.getAttribute('src');
    async function noStored(el: Element) {
      await vi.waitFor(() => expect(src(el)).toMatch(/\/poster/));
      el.querySelector('.sf-model__poster')!.dispatchEvent(new Event('error'));
      flush();
    }

    it('draws one once the card comes near, keeps it for the next time, and lets go of its URL', async () => {
      let done!: (b: Blob) => void;
      modelPoster.mockImplementationOnce(() => new Promise((r) => (done = r)));
      const first = setup([model({ id: 'near' })]);
      await noStored(first.el);
      expect(observers).toHaveLength(1);
      expect(observers[0]!.options).toMatchObject({ rootMargin: '200px' });
      observers[0]!.see(false);
      await flushPromises();
      expect(fetchFile).not.toHaveBeenCalled();
      expect(icon(first.el)).toBeNull();

      observers[0]!.see(true);
      flush();
      expect(first.el.querySelector('.sf-model__preview void-spinner')!.getAttribute('label')).toBe('Loading part.stl');
      expect(icon(first.el)).toBeNull();
      await vi.waitFor(() => expect(modelPoster).toHaveBeenCalledTimes(1));
      expect(modelPoster.mock.calls[0]![1]).toBe('part.stl');
      done(new Blob(['still']));
      await vi.waitFor(() => expect(src(first.el)).toBe('blob:1'));
      expect(first.el.querySelector('void-spinner')).toBeNull();

      disposers.pop()!();
      expect(revoked).toEqual(['blob:1']);
      const second = setup([model({ id: 'near' })]);
      await noStored(second.el);
      observers[1]!.see(true);
      await vi.waitFor(() => expect(src(second.el)).toBe('blob:2'));
      expect(fetchFile).toHaveBeenCalledTimes(1);
      expect(modelPoster).toHaveBeenCalledTimes(1);
    });

    it('draws one when there is no link to the stored one, or no IntersectionObserver', async () => {
      vi.stubGlobal('IntersectionObserver', undefined);
      const { el } = setup([model({ id: 'nolink' })], vi.fn<RefreshLink>(async () => null));
      await vi.waitFor(() => expect(src(el)).toBe('blob:1'));
      expect(fetchFile).toHaveBeenCalledWith('http://h/media/a1?n=0', expect.anything());
    });

    it.each([
      ['it cannot be drawn', () => modelPoster.mockResolvedValue(null)],
      ['the file cannot be fetched', () => fetchFile.mockRejectedValue(new Error('offline'))],
    ])('shows the icon when %s', async (_, given) => {
      given();
      const { el } = setup([model({ id: 'bad' })]);
      await noStored(el);
      observers[0]!.see(true);
      await vi.waitFor(() => expect(icon(el)).not.toBeNull());
      expect(el.querySelector('.sf-model__preview void-spinner, .sf-model__poster')).toBeNull();
    });

    it('stops when the card goes away', async () => {
      modelPoster.mockImplementation(() => new Promise(() => {}));
      const { el } = setup([model({ id: 'left' })]);
      await noStored(el);
      observers[0]!.see(true);
      await vi.waitFor(() => expect(modelPoster).toHaveBeenCalledTimes(1));
      disposers.pop()!();
      expect(modelPoster.mock.calls[0]![2].aborted).toBe(true);
      expect(made).toBe(0);
    });
  });

  it('gets a new link for a picture that comes into view after its link has expired', async () => {
    let n = 0;
    const refreshLink = vi.fn<RefreshLink>(async (id) => ({ url: `http://h/media/${id}?n=${++n}`, urlExpiresAt: later(n === 1 ? -1000 : 600_000) }));
    const { el } = setup([model()], refreshLink);
    await flushPromises();
    flush();
    const src = () => el.querySelector('.sf-model__poster')?.getAttribute('src');
    expect(src()).toBe('http://h/media/m1/poster?n=1');
    el.querySelector('.sf-model__poster')!.dispatchEvent(new Event('error'));
    await flushPromises();
    flush();
    expect(src()).toBe('http://h/media/m1/poster?n=2');
    expect(observers).toHaveLength(0);
    // Once: after that it is drawn from the file.
    el.querySelector('.sf-model__poster')!.dispatchEvent(new Event('error'));
    flush();
    expect(src()).toBeUndefined();
    expect(observers).toHaveLength(1);
  });

  it('has Download in its options menu, and no buttons beside it', () => {
    const { el } = setup([model()]);
    expect([...el.querySelectorAll('.sf-model void-dropdown-menu-item')].map((i) => i.textContent)).toEqual(['Download']);
    expect([...el.querySelectorAll('.sf-model void-button')].map((b) => b.getAttribute('aria-label'))).toEqual(['More options for part.stl']);
  });

  it('offers a model that is too large, or no model by its content, as a file only', () => {
    const { el } = setup([model({ sizeBytes: 50 * 1024 * 1024 + 1 }), model({ id: 'm2', contentType: 'application/zip', filename: 'bomb.3mf' })]);
    expect(el.querySelector('.sf-model')).toBeNull();
    expect(el.querySelectorAll('void-file-chip')).toHaveLength(2);
  });
});

describe('MessageAttachments', () => {
  it('offers View beside Download for Markdown, PDF and Word files up to the size limit', async () => {
    const doc = (id: string, filename: string, contentType: string, sizeBytes = 1000) =>
      image({ id, filename, contentType, sizeBytes, inline: false, width: undefined, height: undefined });
    const { el, refreshLink } = setup([
      doc('md', 'notes.md', 'text/plain'),
      doc('pdf', 'handbook.pdf', 'application/pdf'),
      doc('docx', 'plan.docx', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document'),
      doc('big', 'huge.pdf', 'application/pdf', 25 * 1024 * 1024 + 1),
      doc('txt', 'notes.txt', 'text/plain'),
    ]);
    const cards = [...el.querySelectorAll('.sf-doc-file')];
    expect(cards.map((c) => c.getAttribute('data-document'))).toEqual(['markdown', 'pdf', 'docx']);
    for (const card of cards) {
      const buttons = [...card.querySelectorAll('.sf-doc-file__actions void-button')];
      expect(buttons.map((b) => b.textContent?.trim())).toEqual(['View', 'Download']);
      for (const b of buttons) {
        expect(b.getAttribute('size')).toBe('sm');
        expect(b.getAttribute('variant')).toBe('outline');
      }
      // The name doesn't download: it opens the viewer.
      await (card.querySelector('void-file-chip') as any).updateComplete;
      expect(card.querySelector('void-file-chip a[href]')).toBeNull();
    }
    // Too big to view, or not a document: the plain download card, as before.
    const chips = [...el.querySelectorAll('.sf-msg__files > void-file-chip')] as any[];
    expect(chips.map((c) => c.getAttribute('name') ?? c.name)).toEqual(['huge.pdf', 'notes.txt']);

    // Download in a card saves from a fresh download link.
    const followed: string[] = [];
    el.addEventListener('click', (e) => {
      const link = (e.target as Element).closest('a');
      if (link) followed.push(link.getAttribute('href')!);
      e.preventDefault();
    });
    cards[1]!.querySelectorAll('void-button')[1]!.dispatchEvent(new CustomEvent('void-click'));
    await vi.waitFor(() => expect(followed).toHaveLength(1));
    expect(refreshLink).toHaveBeenCalledWith('pdf', 'attachment');
    expect(followed[0]).toContain('/media/pdf?disp=attachment');
  });

  it('shows inline types in place and everything else as a download', async () => {
    const { el } = setup([
      image(),
      image({ id: 'v', filename: 'a.mp4', contentType: 'video/mp4' }),
      image({ id: 's', filename: 'a.mp3', contentType: 'audio/mpeg', width: undefined, height: undefined }),
      image({ id: 'svg', filename: 'a.svg', contentType: 'image/svg+xml' }),
      image({ id: 'mov', filename: 'a.mov', contentType: 'video/quicktime', inline: false }),
      image({ id: 'off', filename: 'off.png', url: undefined }),
    ]);
    expect([...el.querySelectorAll('void-image > img')].map((e) => e.getAttribute('alt'))).toEqual(['cat.png']);
    const players = [...el.querySelectorAll('video, audio')];
    expect(players.map((e) => [e.localName, e.getAttribute('aria-label'), e.getAttribute('preload')])).toEqual([
      ['video', 'a.mp4', 'metadata'],
      ['audio', 'a.mp3', 'metadata'],
    ]);
    const chips = [...el.querySelectorAll('void-file-chip')] as any[];
    expect(chips.map((c) => c.name)).toEqual(['a.svg', 'a.mov', 'off.png']);
    expect(chips[1].href).toBe('http://h/media/a1?n=0');
  });

  describe('loading audio and video ahead', () => {
    const MiB = 1024 * 1024;
    const clip = (over: Partial<Attachment> = {}) =>
      image({ filename: 'clip.ogg', contentType: 'audio/ogg', sizeBytes: 13_545, width: undefined, height: undefined, ...over });
    const preload = (el: Element) => el.querySelector('audio, video')!.getAttribute('preload');
    afterEach(() => vi.unstubAllGlobals());

    it.each([
      ['a small Ogg clip', clip(), 'auto'],
      ['an Ogg type with a codec', clip({ contentType: 'audio/ogg; codecs=opus' }), 'auto'],
      ['audio/opus', clip({ contentType: 'audio/opus' }), 'auto'],
      ['an Ogg clip of exactly 5 MiB', clip({ sizeBytes: 5 * MiB }), 'auto'],
      ['a larger Ogg clip', clip({ sizeBytes: 5 * MiB + 1 }), 'metadata'],
      ['an MP3', clip({ contentType: 'audio/mpeg' }), 'metadata'],
      ['WebM audio', clip({ contentType: 'audio/webm' }), 'metadata'],
      ['a video', clip({ contentType: 'video/mp4' }), 'metadata'],
    ])('%s', (_, attachment, expected) => {
      expect(preload(setup([attachment]).el)).toBe(expected);
    });

    it('waits until an Ogg clip is near the visible part of the list, then keeps it', () => {
      let report!: (near: boolean) => void;
      const observe = vi.fn();
      const disconnect = vi.fn();
      vi.stubGlobal(
        'IntersectionObserver',
        class {
          observe = observe;
          disconnect = disconnect;
          constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
            report = (near) => callback([{ isIntersecting: near }]);
          }
        },
      );
      expect(preload(setup([clip({ contentType: 'audio/mpeg' })]).el)).toBe('metadata');
      expect(observe).not.toHaveBeenCalled();

      const { el } = setup([clip()]);
      expect(observe).toHaveBeenCalledWith(el.querySelector('void-player'));
      // Not "metadata": WebKitGTK keeps the wrong length it finds that way, even after a change to "auto".
      expect(preload(el)).toBe('none');
      report(false);
      flush();
      expect(preload(el)).toBe('none');
      report(true);
      flush();
      expect(preload(el)).toBe('auto');
      expect(disconnect).toHaveBeenCalled();
    });
  });

  it('stops after three fresh links in a row, then offers the file and a retry', async () => {
    const { el, img, fail, refreshLink } = setup([image()]);
    for (let i = 1; i <= 3; i++) {
      await fail();
      expect(img().getAttribute('src')).toContain(`n=${i}`);
      expect(el.textContent).not.toContain("couldn't be loaded");
    }
    await fail();
    await fail();
    expect(refreshLink.mock.calls.filter(([, d]) => d === 'inline')).toHaveLength(3);
    expect(el.textContent).toContain("This image couldn't be loaded.");
    expect((el.querySelector('void-file-chip') as any).href).toContain('disp=attachment');

    const before = img();
    el.querySelector('.sf-media-failed void-button')!.dispatchEvent(new CustomEvent('void-click'));
    await flushPromises();
    expect(refreshLink.mock.calls.filter(([, d]) => d === 'inline')).toHaveLength(4);
    expect(el.textContent).not.toContain("couldn't be loaded");
    expect(img()).toBe(before);
  });

  it('counts again from zero once the file has loaded', async () => {
    const { el, img, fail, refreshLink } = setup([image()]);
    for (let i = 0; i < 3; i++) await fail();
    img().dispatchEvent(new Event('load'));
    for (let i = 0; i < 3; i++) await fail();
    expect(refreshLink).toHaveBeenCalledTimes(6);
    expect(el.textContent).not.toContain("couldn't be loaded");
  });

  it('gives up at once when the server says the link was still good, or has none', async () => {
    for (const answer of [{ url: 'http://h/media/a1?n=0', urlExpiresAt: later(1000) }, null]) {
      const { el, fail, refreshLink } = setup([image()], vi.fn<RefreshLink>(async () => answer));
      await fail();
      expect(refreshLink.mock.calls.filter(([, d]) => d === 'inline')).toHaveLength(1);
      expect(el.textContent).toContain("This image couldn't be loaded.");
    }
  });

  it('lets go of the failed image before trying the same link again', async () => {
    const same = { url: 'http://h/media/a1?n=0', urlExpiresAt: later(600_000) };
    const { el, img, fail } = setup([image()], vi.fn<RefreshLink>(async () => same));
    await fail();
    const before = img();
    const changes: (string | null)[] = [];
    const observer = new MutationObserver((records) => changes.push(...records.map((r) => r.oldValue)));
    observer.observe(before, { attributeFilter: ['src'], attributeOldValue: true });
    el.querySelector('.sf-media-failed void-button')!.dispatchEvent(new CustomEvent('void-click'));
    await flushPromises();
    observer.disconnect();
    expect(changes).toEqual([same.url, null]); // Removed, then set again.
    expect(img()).toBe(before);
    expect(img().getAttribute('src')).toBe(same.url);
  });

  it('keeps a working link when history brings a new one, and takes it once the old has expired', () => {
    const { img, setAttachments } = setup([image()]);
    const first = img();
    setAttachments([image({ url: 'http://h/media/a1?n=8' })]);
    flush();
    expect(img().getAttribute('src')).toContain('n=0');

    const old = setup([image({ urlExpiresAt: later(1000) })]);
    old.setAttachments([image({ url: 'http://h/media/a1?n=9' })]);
    flush();
    expect(old.img().getAttribute('src')).toContain('n=9');
    expect(img()).toBe(first);
  });

  describe('when links have expired', () => {
    // An update loop makes flush() throw in Solid's development build; in production it never returns.
    it('settles when an update brings the same expired link again', () => {
      const expired = { url: 'http://h/media/a1?n=0', urlExpiresAt: later(-60_000) };
      const { img, setAttachments } = setup([image(expired)]);
      const src = img().getAttribute('src');
      setAttachments([image(expired)]);
      flush();
      expect(img().getAttribute('src')).toBe(src);
    });

    it('settles without taking a different link that has expired too, then takes one that works', () => {
      const { img, setAttachments } = setup([image({ urlExpiresAt: later(-60_000) })]);
      const element = img();
      setAttachments([image({ url: 'http://h/media/a1?n=1', urlExpiresAt: later(-30_000) })]);
      flush();
      expect(img().getAttribute('src')).toContain('n=0');
      setAttachments([image({ url: 'http://h/media/a1?n=2' })]);
      flush();
      expect(img().getAttribute('src')).toContain('n=2');
      expect(img()).toBe(element);
    });

    it('settles when one of two expired images gets a fresh link', () => {
      const message = {
        id: 1,
        from: 'bob',
        body: '',
        sentAt: later(0),
        attachments: [
          image({ urlExpiresAt: later(-60_000) }),
          image({ id: 'a2', url: 'http://h/media/a2?n=0', urlExpiresAt: later(-60_000) }),
        ],
      } as Message;
      const { el, setAttachments } = setup(message.attachments!);
      const [updated] = withAttachmentUrls([message], {
        a1: { url: 'http://h/media/a1?n=1', urlExpiresAt: later(600_000) },
      });
      setAttachments(updated!.attachments!);
      flush();
      const sources = [...el.querySelectorAll('void-image > img')].map((i) => i.getAttribute('src'));
      expect(sources).toEqual(['http://h/media/a1?n=1', 'http://h/media/a2?n=0']);
    });
  });

  it('gets a new link on the same element when one is about to expire', async () => {
    const { el, refreshLink } = setup([image({ id: 'v', contentType: 'video/mp4' })]);
    const video = el.querySelector('video')!;
    el.querySelector('void-player')!.dispatchEvent(new CustomEvent('void-expire', { detail: { reason: 'expires' } }));
    await flushPromises();
    expect(refreshLink).toHaveBeenCalledWith('v', 'inline');
    expect(el.querySelector('video')).toBe(video);
    expect(video.getAttribute('src')).toContain('n=1');
  });

  it('gets a fresh link when an expired download is pressed', async () => {
    const pdf = image({ id: 'p', filename: 'a b.zip', contentType: 'application/zip', inline: false, urlExpiresAt: later(-1000) });
    // Not the timer's refresh: that one may never have run while the computer slept.
    const { el, refreshLink } = setup([pdf], links());
    const chip = el.querySelector('void-file-chip') as any;
    await chip.updateComplete;
    const followed: string[] = [];
    el.addEventListener('click', (e) => {
      const link = (e.target as Element).closest('a');
      if (link && !e.defaultPrevented) followed.push(link.href);
      e.preventDefault();
    });
    chip.querySelector('a').click();
    expect(followed).toEqual([]);
    await vi.waitFor(() => expect(followed).toHaveLength(1));
    expect(followed[0]).toContain('disp=attachment&n=1');
    expect(refreshLink).toHaveBeenCalledWith('p', 'attachment');
  });
});

describe('the large view of the images', () => {
  const two = () => [image({ id: 'i1', filename: 'one.png' }), image({ id: 'i2', filename: 'Straße – zwei.png' })];
  const open = async (el: HTMLElement) => {
    el.querySelector('void-image')!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    await flushPromises();
    await flushPromises();
  };

  it("gets a download link for every image of the message once it opens, and never shows it in the picture", async () => {
    const { el, refreshLink } = setup(two());
    await flushPromises();
    expect(refreshLink).not.toHaveBeenCalledWith(expect.anything(), 'attachment');
    await open(el);
    expect(refreshLink.mock.calls.filter(([, d]) => d === 'attachment').map(([id]) => id).sort()).toEqual(['i1', 'i2']);
    const frames = [...el.querySelectorAll('void-image')];
    expect(frames.map((f) => f.getAttribute('download-src'))).toEqual([
      expect.stringMatching(/^http:\/\/h\/media\/i1\?disp=attachment/),
      expect.stringMatching(/^http:\/\/h\/media\/i2\?disp=attachment/),
    ]);
    for (const f of frames) expect(f.querySelector('img')!.getAttribute('src')).toContain('n=0');
  });

  it('replaces a download link before it expires, while the view is open', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    try {
      let n = 0;
      const refreshLink = vi.fn<RefreshLink>(async (id, disposition) => ({
        url: `http://h/media/${id}?disp=${disposition}&n=${++n}`,
        urlExpiresAt: later(120_000),
      }));
      const { el } = setup([image()], refreshLink);
      el.querySelector('void-image')!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
      await vi.advanceTimersByTimeAsync(10);
      const frame = el.querySelector('void-image')!;
      expect(frame.getAttribute('download-src')).toContain('n=1');
      await vi.advanceTimersByTimeAsync(61_000);
      expect(frame.getAttribute('download-src')).toContain('n=2');
      const saves = () => refreshLink.mock.calls.filter(([, d]) => d === 'attachment').length;
      expect(saves()).toBe(2);
      frame.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
      await vi.advanceTimersByTimeAsync(600_000);
      expect(saves()).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('gives each image the sender, the time and the message text for the view', async () => {
    const el = renderInto(() => (
      <MessageAttachments
        attachments={[image()]}
        group="message-1"
        refreshLink={links()}
        sender={{ name: 'helper', type: 'agent', sentAt: new Date().toISOString() }}
        caption="The waterfall was the best part of the weekend."
      />
    ));
    const header = el.querySelector('void-image > void-image-header')!;
    expect((header.querySelector('void-avatar') as any).initials).toBe('HE');
    expect(header.textContent).toContain('helper');
    expect(header.textContent).toContain('agent');
    expect(header.textContent).toMatch(/Today at \d/);
    expect(el.querySelector('void-image > void-image-caption')!.textContent).toBe('The waterfall was the best part of the weekend.');
  });

  it('formats the Markdown of the caption, with nothing interactive in it', () => {
    const el = renderInto(() => (
      <MessageAttachments
        attachments={[image()]}
        group="message-1"
        refreshLink={links()}
        caption={'## Cover\n\nPick **bold** or `code`, see [docs](https://example.com) @kazw #general\n\n- one\n- *two*\n\n<img src=x onerror=alert(1)>'}
      />
    ));
    const text = el.querySelector('void-image-caption > .sf-viewer-caption__text')!;
    expect([...text.querySelectorAll('strong')].map((n) => n.textContent)).toEqual(['Cover', 'bold']);
    expect(text.querySelector('code')!.textContent).toBe('code');
    expect(text.querySelector('em')!.textContent).toBe('two');
    expect(text.querySelector('.sf-md-inert-link')!.textContent).toBe('docs');
    expect(text.querySelector('.sf-mention')!.textContent).toBe('@kazw');
    expect(text.querySelector('.sf-channel-ref')!.textContent).toBe('#general');
    expect(text.textContent).toContain('• one');
    expect(text.textContent).toContain('<img src=x onerror=alert(1)>');
    expect(text.textContent).not.toMatch(/\*|##|`/);
    // The line clamp counts lines of one inline run: no blocks, and no control or raw HTML.
    expect(text.querySelector('a, button, img, p, ul, li, h2, [tabindex]')).toBeNull();
  });

  it('leaves out the caption of a message without text', () => {
    const el = renderInto(() => (
      <MessageAttachments attachments={[image()]} group="message-1" refreshLink={links()} caption="  " />
    ));
    expect(el.querySelector('void-image-caption')).toBeNull();
  });
});

describe('Download beside audio and video', () => {
  const clips = () => [
    image({ id: 'v', filename: 'holiday clip.mp4', contentType: 'video/mp4' }),
    image({ id: 's', filename: 'voice note.mp3', contentType: 'audio/mpeg', width: undefined, height: undefined }),
  ];
  const follow = (el: HTMLElement) => {
    const followed: HTMLAnchorElement[] = [];
    el.addEventListener('click', (e) => {
      const link = (e.target as Element).closest('a');
      if (link) followed.push(link as HTMLAnchorElement);
      e.preventDefault();
    });
    return followed;
  };

  it("turns off the browser's own download in the player's controls, and a desktop video's fullscreen", () => {
    const { el } = setup(clips());
    const media = [...el.querySelectorAll('video, audio')];
    expect(media.map((m) => [m.localName, m.getAttribute('controlslist')])).toEqual([
      ['video', 'nodownload nofullscreen'],
      ['audio', 'nodownload'],
    ]);
  });

  it('shows the name and a Download button below each player, as by a document', () => {
    const { el } = setup(clips());
    const boxes = [...el.querySelectorAll('.sf-media-player')];
    expect(boxes).toHaveLength(2);
    for (const [i, name] of ['holiday clip.mp4', 'voice note.mp3'].entries()) {
      const box = boxes[i]!;
      expect(box.querySelector(':scope > void-player')).not.toBeNull();
      const meta = box.querySelector(':scope > .sf-media-player__meta')!;
      expect(meta.querySelector('.sf-media-player__name')!.textContent).toBe(name);
      const button = meta.querySelector('.sf-media-player__actions > void-button')!;
      expect(button.textContent?.trim()).toBe('Download');
      expect(button.getAttribute('size')).toBe('sm');
      expect(button.getAttribute('variant')).toBe('outline');
      expect(button.getAttribute('aria-label')).toBe(`Download ${name}`);
    }
  });

  it('saves the file under its name from a fresh download link, in the same window', async () => {
    const { el, refreshLink } = setup(clips());
    const followed = follow(el);
    for (const [i, [id, name]] of [['v', 'holiday clip.mp4'], ['s', 'voice note.mp3']].entries()) {
      el.querySelectorAll('.sf-media-player__actions > void-button')[i]!.dispatchEvent(new CustomEvent('void-click'));
      await vi.waitFor(() => expect(followed).toHaveLength(i + 1));
      expect(refreshLink).toHaveBeenCalledWith(id, 'attachment');
      const a = followed[i]!;
      expect(a.getAttribute('href')).toMatch(new RegExp(`^http://h/media/${id}\\?disp=attachment`));
      expect(a.getAttribute('download')).toBe(name);
      expect(a.hasAttribute('target')).toBe(false);
    }
    // The link is gone again once followed.
    expect(el.querySelector('a[download]')).toBeNull();
  });

  it('says so when there is no link to be had, until a later press works', async () => {
    let fail = true;
    const inner = links();
    const refreshLink = vi.fn<RefreshLink>(async (id, d, o) => (fail && d === 'attachment' ? null : inner(id, d, o)));
    const { el } = setup([clips()[0]!], refreshLink);
    const followed = follow(el);
    const press = () => el.querySelector('.sf-media-player__actions > void-button')!.dispatchEvent(new CustomEvent('void-click'));
    press();
    await vi.waitFor(() =>
      expect(el.querySelector('.sf-media-player__error')?.textContent).toBe("Couldn't get this file. Try again."),
    );
    expect(followed).toHaveLength(0);
    fail = false;
    press();
    await vi.waitFor(() => expect(followed).toHaveLength(1));
    expect(el.querySelector('.sf-media-player__error')).toBeNull();
  });

  it('leaves the download to the failure card once a clip has failed', async () => {
    const refreshLink = vi.fn<RefreshLink>(async () => null);
    const { el } = setup([clips()[0]!], refreshLink);
    el.querySelector('video')!.dispatchEvent(new Event('error'));
    await flushPromises();
    await flushPromises();
    expect(el.querySelector('.sf-media-failed void-file-chip')).not.toBeNull();
    expect(el.querySelector('.sf-media-player__meta')).toBeNull();
    // Marked, so the player's size limits don't narrow the failure card.
    expect(el.querySelector('.sf-media-player')!.hasAttribute('data-failed')).toBe(true);
  });
});

describe("a question option's picture", () => {
  it('saves from a fresh download link under its name when Download is pressed in the large view', async () => {
    const refreshLink = links();
    let box!: HTMLDivElement;
    const el = renderInto(() => {
      const gallery = createQuestionGallery(() => ['q1'], refreshLink, () => box);
      return (
        <div ref={box}>
          <QuestionImage attachment={image({ id: 'q1', filename: 'Option A.png' })} group="q-1" gallery={gallery} refreshLink={refreshLink} />
        </div>
      );
    });
    const frame = el.querySelector('void-image')!;
    frame.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    await vi.waitFor(() => expect(frame.getAttribute('download-src')).toMatch(/^http:\/\/h\/media\/q1\?disp=attachment/));
    const followed: HTMLAnchorElement[] = [];
    el.addEventListener('click', (e) => {
      const link = (e.target as Element).closest('a');
      if (link) followed.push(link as HTMLAnchorElement);
      e.preventDefault();
    });
    const download = new CustomEvent('void-download', { detail: { href: frame.getAttribute('download-src') }, cancelable: true });
    frame.dispatchEvent(download);
    expect(download.defaultPrevented).toBe(true);
    await vi.waitFor(() => expect(followed).toHaveLength(1));
    expect(followed[0]!.getAttribute('href')).toMatch(/^http:\/\/h\/media\/q1\?disp=attachment/);
    expect(followed[0]!.getAttribute('download')).toBe('Option A.png');
    expect(followed[0]!.hasAttribute('target')).toBe(false);
  });
});

describe('UploadTray', () => {
  it('shows progress, then that the server is still working, then the size', async () => {
    const [progress, setProgress] = createSignal(40);
    const [state, setState] = createSignal<'uploading' | 'ready' | 'failed'>('uploading');
    const item: UploadItem = {
      id: 'u1',
      file: new File(['abc'], 'fw.bin'),
      name: 'fw.bin',
      state,
      progress,
      error: () => undefined,
      attachment: () => undefined,
      sending: () => false,
    };
    const el = renderInto(() => <UploadTray items={[item]} onRemove={() => {}} onRetry={() => {}} />);
    const text = async () => {
      const chip = el.querySelector('void-file-chip') as any;
      await chip.updateComplete;
      return chip.querySelector('.void-file-chip-detail').textContent;
    };
    expect(await text()).toBe('40%');
    setProgress(100);
    flush();
    expect(await text()).toBe('Finishing…');
    setState('ready');
    flush();
    expect(await text()).toBe('3 bytes');
  });

  it("says Finishing… through Voidable's own attribute, leaving the page's language and other chips alone", async () => {
    const item = uploadItem({ progress: () => 100 });
    const el = renderInto(() => (
      <>
        <UploadTray items={[item]} onRemove={() => {}} onRetry={() => {}} />
        <void-file-chip class="elsewhere" name="other.bin" progress="" />
      </>
    ));
    const tray = el.querySelector('void-attachment-tray')!;
    const chip = tray.querySelector('void-file-chip') as any;
    await chip.updateComplete;
    expect(chip.getAttribute('progress-text')).toBe('Finishing…');
    expect(tray.hasAttribute('lang')).toBe(false);
    const other = el.querySelector('void-file-chip.elsewhere') as any;
    await other.updateComplete;
    expect(other.querySelector('.void-file-chip-detail').textContent).toBe('Uploading');
  });

  it('shows the whole reason an upload failed, with Retry', async () => {
    const reason = 'The server refused this file: it is larger than the 25 MB the administrator allows for one upload.';
    const onRetry = vi.fn();
    const item = uploadItem({ state: () => 'failed', error: () => reason });
    const el = renderInto(() => <UploadTray items={[item]} onRemove={() => {}} onRetry={onRetry} />);
    const chip = el.querySelector('void-file-chip') as any;
    await chip.updateComplete;
    expect(chip.querySelector('.void-file-chip-error').textContent).toBe(reason);
    chip.querySelector('button.void-file-chip-retry, [aria-label^="Retry"]')!.click();
    expect(onRetry).toHaveBeenCalledWith('u1');
  });
});

function uploadItem(over: Partial<UploadItem> = {}): UploadItem {
  return {
    id: 'u1',
    file: new File(['abc'], 'fw.bin'),
    name: 'fw.bin',
    state: () => 'uploading',
    progress: () => 0,
    error: () => undefined,
    attachment: () => undefined,
    sending: () => false,
    ...over,
  };
}
