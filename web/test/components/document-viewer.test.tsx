// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach, vi } from 'vitest';
import { render } from '@solidjs/web';
import type { Attachment } from '@workfort/sharkfin-client';
import DocumentViewer, { DocumentFailed, MarkdownDocument, fetchBytes } from '../../src/components/document-viewer';
import type { RefreshLink } from '../../src/components/attachments';
import { flushPromises } from '../helpers';

const disposers: Array<() => void> = [];
afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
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

const TEXT = '# Release notes\n\nSee **bold** and <b>raw html</b> <img src=x onerror="alert(1)">\n';

describe('MarkdownDocument', () => {
  it('renders the Markdown, and shows the source as plain text when switched to Raw', async () => {
    const el = renderInto(() => <MarkdownDocument text={TEXT} />);
    expect(el.querySelector('h1')?.textContent).toBe('Release notes');
    expect(el.querySelector('strong')?.textContent).toBe('bold');
    // HTML in Markdown is never markup.
    expect(el.querySelector('b, img')).toBeNull();

    const toggle = el.querySelector('void-segmented-control') as HTMLElement & { value: string };
    expect(toggle.value).toBe('rendered');
    toggle.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'raw' }, bubbles: true }));
    await flushPromises();

    const raw = el.querySelector('pre.sf-doc-raw')!;
    expect(raw).not.toBeNull();
    expect(raw.textContent).toBe(TEXT);
    expect(raw.children).toHaveLength(0);
    expect(el.querySelector('h1, strong, b, img')).toBeNull();

    toggle.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'rendered' }, bubbles: true }));
    await flushPromises();
    expect(el.querySelector('h1')?.textContent).toBe('Release notes');
    expect(el.querySelector('pre.sf-doc-raw')).toBeNull();
  });
});

describe('DocumentViewer', () => {
  const attachment: Attachment = {
    id: 'd1',
    filename: 'notes.md',
    contentType: 'text/markdown',
    sizeBytes: 10,
    inline: false,
    url: 'http://h/media/d1',
  } as Attachment;
  const iso = (ms: number) => new Date(Date.now() + ms).toISOString();

  function open(refreshLink: RefreshLink, file = attachment, kind: 'markdown' | 'html' = 'markdown') {
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
      this.open = true;
    };
    HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
      this.open = false;
    };
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({ ok: true, arrayBuffer: async () => new TextEncoder().encode('# Notes').buffer })),
    );
    const onClose = vi.fn();
    const el = renderInto(() => (
      <DocumentViewer attachment={file} kind={kind} refreshLink={refreshLink} onClose={onClose} />
    ));
    return { el, onClose, dialog: el.querySelector('dialog')! };
  }
  afterEach(() => vi.unstubAllGlobals());

  it('shows an HTML file as a page only through a link of the server', async () => {
    const html = { ...attachment, filename: 'page.html', contentType: 'application/octet-stream' };
    const show = async (url: string) => {
      const { el } = open(async () => ({ url, urlExpiresAt: iso(600_000) }), html, 'html');
      await flushPromises();
      return el;
    };
    const served = await show('http://h/media/d1?sig=x');
    expect(served.querySelector('iframe')?.getAttribute('src')).toBe('http://h/media/d1/html-preview?sig=x');
    const stored = await show('https://bucket.storage.example/blobs/d1?sig=x');
    expect(stored.querySelector('iframe')).toBeNull();
    expect(stored.textContent).toContain("This file couldn't be loaded.");
  });

  it('closes on a press outside the document, on Escape (cancel), and not on a press inside it', async () => {
    const { dialog, onClose } = open(async () => ({ url: 'http://h/save', urlExpiresAt: iso(600_000) }));
    await flushPromises();
    expect(dialog.open).toBe(true);
    expect(dialog.querySelector('h1')?.textContent).toBe('Notes');

    dialog.querySelector('h1')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(onClose).not.toHaveBeenCalled();
    dialog.querySelector('.void-image-viewer-body')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(onClose).toHaveBeenCalledTimes(1);

    const cancel = new Event('cancel', { cancelable: true });
    dialog.dispatchEvent(cancel);
    expect(cancel.defaultPrevented).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('follows Download only with the fresh link once the one it had has expired', async () => {
    let n = 0;
    const refreshLink = vi.fn<RefreshLink>(async (_id, _disposition, opts) =>
      opts?.proxy
        ? { url: 'http://h/proxy/d1' }
        : // The first link is already about to expire; the next ones are good.
          { url: `http://h/save?n=${++n}`, urlExpiresAt: n === 1 ? iso(1000) : iso(600_000) },
    );
    const { el } = open(refreshLink);
    await flushPromises();
    const save = el.querySelector<HTMLAnchorElement>('a.void-image-viewer-download')!;
    expect(save.getAttribute('href')).toBe('http://h/save?n=1');

    const followed: string[] = [];
    el.addEventListener('click', (e) => {
      const a = (e.target as Element).closest('a');
      if (!a) return;
      if (!e.defaultPrevented) followed.push(a.getAttribute('href')!);
      e.preventDefault();
    });
    save.click();
    await flushPromises();
    // Written and followed in one go: the anchor has to have the new link before it is clicked.
    expect(followed).toEqual(['http://h/save?n=2']);
  });
});

describe('fetchBytes', () => {
  afterEach(() => vi.unstubAllGlobals());

  // Scope serves the file from its own origin and answers 401 without the session cookie.
  it('DocumentViewerFetchBytesUsesSameOriginCredentials', async () => {
    const bytes = new TextEncoder().encode('# Notes').buffer;
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => ({ ok: true, arrayBuffer: async () => bytes }));
    vi.stubGlobal('fetch', fetchMock);
    const url = '/forts/home/api/sharkfin/media/d1';
    const refreshLink = vi.fn<RefreshLink>(async () => ({ url }));

    await expect(fetchBytes({ id: 'd1' } as Attachment, refreshLink)).resolves.toBe(bytes);

    expect(refreshLink).toHaveBeenCalledWith('d1', 'attachment', { proxy: true });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(url, expect.objectContaining({ credentials: 'same-origin' }));
  });
});

describe('DocumentFailed', () => {
  it('draws Try again and Download as the same bordered button', () => {
    const el = renderInto(() => <DocumentFailed text="Failed" onRetry={() => {}} onDownload={() => {}} />);
    const buttons = [...el.querySelectorAll('void-button')];
    expect(buttons.map((b) => b.textContent?.trim())).toEqual(['Try again', 'Download']);
    expect(buttons.map((b) => b.getAttribute('variant'))).toEqual(['outline', 'outline']);
  });
});
