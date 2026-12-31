// SPDX-License-Identifier: Apache-2.0
// The large view of a Markdown, PDF, Word or HTML file: the content a message's gallery shows in its lightbox, or, with an
// older Voidable that has no `void-lightbox`, a viewer of its own. Loaded when a file is first opened; the PDF and
// Word renderers each load when a file of their kind is.
import { For, Match, Show, Switch, createEffect, createSignal, flush, onCleanup, onSettled } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { Attachment } from '@workfort/sharkfin-client';
import type { DeepLinkTarget } from '../lib/deeplink';
import { isLinkExpired } from '../lib/attachments';
import { domEvent, voidEvents } from '../lib/void-events';
import { htmlPreviewUrl, type DocumentKind } from '../lib/documents';
import type { OpenPdf, PDFDocumentProxy, PDFPageProxy, RenderTask } from '../lib/pdf';
import { MarkdownContent, type RenderCode, type RenderText } from './markdown-content';
import { ViewerHeader, sentWhen, type RefreshLink, type ViewerSender } from './attachments';

/** What the viewer shows a Markdown file's text with: the message's own rich text (mentions, channels). */
export interface TextRendering {
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

/** A Markdown file, rendered or as its source. */
export function MarkdownDocument(props: { text: string } & TextRendering) {
  const [mode, setMode] = createSignal<'rendered' | 'raw'>('rendered');
  return (
    <div class="sf-doc">
      <div class="sf-doc-toolbar">
        <void-segmented-control
          size="sm"
          aria-label="Show the file"
          prop:value={mode()}
          ref={voidEvents('void-segmented-control', {
            'void-change': (e) => setMode(e.detail.value === 'raw' ? 'raw' : 'rendered'),
          })}
        >
          <void-segmented-control-item value="rendered">Rendered</void-segmented-control-item>
          <void-segmented-control-item value="raw">Raw</void-segmented-control-item>
        </void-segmented-control>
      </div>
      <div class="sf-doc-scroll" tabindex="0" aria-label="Document">
        <div class="sf-doc-sheet">
          <Show
            when={mode() === 'raw'}
            fallback={
              <MarkdownContent
                content={props.text}
                compact={false}
                renderText={props.renderText}
                renderCode={props.renderCode}
                onNavigateDeepLink={props.onNavigateDeepLink}
              />
            }
          >
            <pre class="sf-doc-raw">{props.text}</pre>
          </Show>
        </div>
      </div>
    </div>
  );
}

/** What the viewer says when a file can't be shown, with the file to download instead. */
export function DocumentFailed(props: { text: string; onDownload: () => void; onRetry?: () => void }) {
  return (
    <div class="sf-doc-state sf-doc-state--failed">
      <p role="alert">{props.text}</p>
      <div class="sf-doc-state__actions">
        <Show when={props.onRetry}>
          {(retry) => (
            <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => retry()() })}>
              Try again
            </void-button>
          )}
        </Show>
        <void-button size="sm" variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onDownload() })}>
          Download
        </void-button>
      </div>
    </div>
  );
}

export function Loading(props: { label: string }) {
  return (
    <div class="sf-doc-state">
      <void-spinner label={props.label} />
    </div>
  );
}

/** A Word file, converted to clean HTML. */
function DocxDocument(props: { data: ArrayBuffer; onDownload: () => void }) {
  const [html, setHtml] = createSignal<string | null>(null);
  const [failed, setFailed] = createSignal(false);
  // Sanitized by convertDocx: no scripts, styles, handlers or frames, and links that open a new tab. Set as the
  // children of void-prose itself, whose rules are for its direct children.
  let sheet: HTMLElement | undefined;
  createEffect(
    () => html(),
    (value) => {
      if (sheet) sheet.innerHTML = value ?? '';
    },
  );
  let disposed = false;
  onCleanup(() => (disposed = true));
  onSettled(() => {
    void (async () => {
      try {
        const { convertDocx } = await import('../lib/docx');
        const out = await convertDocx(props.data);
        if (!disposed) setHtml(out);
      } catch {
        if (!disposed) setFailed(true);
      }
    })();
  });
  return (
    <Switch fallback={<Loading label="Opening the document" />}>
      <Match when={failed()}>
        <DocumentFailed text="This Word file couldn't be shown. It may be damaged, or in a form the viewer doesn't read." onDownload={props.onDownload} />
      </Match>
      <Match when={html() !== null}>
        <div class="sf-doc">
          <div class="sf-doc-scroll" tabindex="0" aria-label="Document">
            <void-prose class="sf-doc-sheet sf-doc-docx" width="full" ref={(el) => (sheet = el)}></void-prose>
          </div>
        </div>
      </Match>
    </Switch>
  );
}

/** Zoom steps, as shares of the page's printed size. */
const ZOOM_STEPS = [0.5, 0.67, 0.75, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3];
/** CSS pixels per PDF point: at 100% a page is as large as printed. */
const CSS_UNITS = 96 / 72;
/** The most the first view enlarges a page to fit the width, as pdf.js's own viewer does. */
const MAX_AUTO_ZOOM = 1.25;

/** A PDF, its pages drawn as they come into view. */
function PdfDocument(props: { data: ArrayBuffer; onDownload: () => void }) {
  let scroller: HTMLDivElement | undefined;
  const [doc, setDoc] = createSignal<PDFDocumentProxy | null>(null);
  let opened: OpenPdf | undefined;
  const [failed, setFailed] = createSignal(false);
  /** The width and height of each page at 100%, as far as they are known: page 1's stands in for the rest. */
  const [sizes, setSizes] = createSignal<{ width: number; height: number }[]>([]);
  const [zoom, setZoom] = createSignal<number | 'fit' | 'auto'>('auto');
  const [width, setWidth] = createSignal(0);
  const [current, setCurrent] = createSignal(1);
  let disposed = false;
  onCleanup(() => {
    disposed = true;
    void opened?.close();
  });

  onSettled(() => {
    void (async () => {
      try {
        const { openPdf } = await import('../lib/pdf');
        opened = await openPdf(props.data);
        if (disposed) return void opened.close();
        const pdf = opened.pdf;
        const first = (await pdf.getPage(1)).getViewport({ scale: 1 });
        if (disposed) return;
        setSizes(Array.from({ length: pdf.numPages }, () => ({ width: first.width, height: first.height })));
        setDoc(pdf);
      } catch {
        if (!disposed) setFailed(true);
      }
    })();
  });

  /** The scroller of the pages, once the PDF has opened: its width is what fit width fits. */
  function watchWidth(el: HTMLDivElement): void {
    scroller = el;
    const observer = new ResizeObserver(() => setWidth(el.clientWidth));
    observer.observe(el);
    onCleanup(() => observer.disconnect());
  }

  /** The zoom pages are shown at, as a share of their printed size: the chosen one, or what fits the width. */
  const zoomed = () => {
    const z = zoom();
    if (typeof z === 'number') return z;
    const page = sizes()[0];
    const room = width() - 2 * 16;
    const fit = page && room > 0 ? Math.min(Math.max(room / (page.width * CSS_UNITS), 0.25), 4) : 1;
    // At first no larger than a little over the printed size: a wide window would make one page fill it.
    return z === 'auto' ? Math.min(fit, MAX_AUTO_ZOOM) : fit;
  };
  /** CSS pixels per PDF point. */
  const scale = () => zoomed() * CSS_UNITS;
  const step = (dir: 1 | -1) => {
    const now = zoomed();
    const next = dir > 0 ? ZOOM_STEPS.find((s) => s > now + 0.001) : [...ZOOM_STEPS].reverse().find((s) => s < now - 0.001);
    if (next) setZoom(next);
  };

  function onScroll(): void {
    if (!scroller) return;
    const pages = scroller.querySelectorAll<HTMLElement>('.sf-pdf-page');
    const top = scroller.scrollTop + scroller.clientHeight / 3;
    let n = 1;
    for (const [i, page] of pages.entries()) {
      if (page.offsetTop <= top) n = i + 1;
      else break;
    }
    setCurrent(n);
  }

  return (
    <Switch fallback={<Loading label="Opening the PDF" />}>
      <Match when={failed()}>
        <DocumentFailed text="This PDF couldn't be shown. It may be damaged, or protected with a password." onDownload={props.onDownload} />
      </Match>
      <Match when={doc()}>
        {(pdf) => (
          <div class="sf-doc">
            <div class="sf-doc-toolbar" role="toolbar" aria-label="PDF">
              <void-button
                size="sm"
                variant="ghost"
                aria-label="Zoom out"
                disabled={zoomed() <= ZOOM_STEPS[0]! + 0.001}
                ref={voidEvents('void-button', { 'void-click': () => step(-1) })}
              >
                −
              </void-button>
              <span class="sf-doc-toolbar__zoom" aria-live="polite">
                {Math.round(zoomed() * 100)}%
              </span>
              <void-button
                size="sm"
                variant="ghost"
                aria-label="Zoom in"
                disabled={zoomed() >= ZOOM_STEPS.at(-1)! - 0.001}
                ref={voidEvents('void-button', { 'void-click': () => step(1) })}
              >
                +
              </void-button>
              <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => setZoom('fit') })}>
                Fit width
              </void-button>
              <span class="sf-doc-toolbar__page" data-testid="pdf-page-count">
                Page {current()} of {pdf().numPages}
              </span>
            </div>
            <div ref={watchWidth} class="sf-doc-scroll sf-pdf" tabindex="0" aria-label="Document" onScroll={onScroll}>
              <Show when={width() > 0}>
                <For each={sizes()}>
                  {(size, i) => (
                    <PdfPage
                      pdf={pdf()}
                      number={i() + 1}
                      size={size}
                      scale={scale()}
                      root={scroller!}
                      onSize={(s) => setSizes((prev) => prev.map((p, j) => (j === i() ? s : p)))}
                    />
                  )}
                </For>
              </Show>
            </div>
          </div>
        )}
      </Match>
    </Switch>
  );
}

function PdfPage(props: {
  pdf: PDFDocumentProxy;
  number: number;
  size: { width: number; height: number };
  scale: number;
  root: HTMLElement;
  onSize: (size: { width: number; height: number }) => void;
}) {
  let frame!: HTMLDivElement;
  const [near, setNear] = createSignal(false);
  const [canvas, setCanvas] = createSignal<HTMLCanvasElement | null>(null);
  let page: PDFPageProxy | undefined;
  let task: RenderTask | undefined;
  let drawn = '';
  onCleanup(() => {
    task?.cancel();
    page?.cleanup();
  });

  onSettled(() => {
    const observer = new IntersectionObserver((entries) => setNear(entries.some((e) => e.isIntersecting)), {
      root: props.root,
      rootMargin: '100% 0px',
    });
    observer.observe(frame);
    return () => observer.disconnect();
  });

  type Drawing = { scale: number; pdf: PDFDocumentProxy; number: number; size: { width: number; height: number }; onSize: (size: { width: number; height: number }) => void };
  async function draw({ scale, pdf, number, size, onSize }: Drawing): Promise<void> {
    const key = `${scale}`;
    if (drawn === key) return;
    drawn = key;
    task?.cancel();
    try {
      page ??= await pdf.getPage(number);
      const base = page.getViewport({ scale: 1 });
      if (base.width !== size.width || base.height !== size.height) onSize({ width: base.width, height: base.height });
      const ratio = window.devicePixelRatio || 1;
      const viewport = page.getViewport({ scale: scale * ratio });
      const next = document.createElement('canvas');
      next.width = Math.floor(viewport.width);
      next.height = Math.floor(viewport.height);
      next.setAttribute('aria-hidden', 'true');
      task = page.render({ canvas: next, viewport });
      await task.promise;
      if (drawn === key) setCanvas(next);
    } catch {
      // Cancelled by a newer zoom, or the page couldn't be drawn: it stays blank.
      if (drawn === key) drawn = '';
    }
  }

  createEffect(
    () => ({
      isNear: near(),
      drawing: { scale: props.scale, pdf: props.pdf, number: props.number, size: props.size, onSize: props.onSize },
    }),
    ({ isNear, drawing }) => {
      if (!isNear) {
        // A page far away gives back its memory; it is drawn again when it comes near.
        task?.cancel();
        if (drawn) {
          drawn = '';
          setCanvas(null);
        }
        return;
      }
      void draw(drawing);
    },
  );

  return (
    <div
      ref={frame}
      class="sf-pdf-page"
      role="img"
      aria-label={`Page ${props.number}`}
      data-page={props.number}
      data-rendered={canvas() ? 'true' : undefined}
      style={{ width: `${props.size.width * props.scale}px`, height: `${props.size.height * props.scale}px` }}
    >
      {canvas()}
    </div>
  );
}

/** The page in the frame. A new one is a new frame, so the last one's scripts are gone. */
interface HtmlFrame {
  url: string;
  scripts: boolean;
}

/** A file's name on one line. A long one is cut in the middle, so that what kind of file it is stays in view. */
function FileName(props: { name: string }) {
  const cut = () => Math.max(0, props.name.length - 10);
  return (
    <span class="sf-file-name" title={props.name}>
      <span class="sf-file-name__start">{props.name.slice(0, cut())}</span>
      <span class="sf-file-name__end">{props.name.slice(cut())}</span>
    </span>
  );
}

/** Who sent the file and when, as part of a sentence. */
function sentBy(sender: ViewerSender): string {
  const when = sentWhen(sender).replace(/^(Today|Yesterday)\b/, (day) => day.toLowerCase());
  return `From ${sender.name}${when && `, ${when}`}`;
}

/**
 * An HTML file, in a sandboxed frame of an origin of its own. The server's policy for the page and the frame's sandbox
 * both keep its scripts off until the reader has confirmed that they may run.
 */
function HtmlDocument(props: { attachment: Attachment; sender?: ViewerSender; refreshLink?: RefreshLink; onDownload: () => void }) {
  const [frame, setFrame] = createSignal<HtmlFrame | null>(null);
  const [scripts, setScripts] = createSignal(false);
  const [failed, setFailed] = createSignal(false);
  const [asking, setAsking] = createSignal(false);
  /** The page's theme, as it was when the question was last asked. */
  const [pageTheme, setPageTheme] = createSignal('');
  /** Counts the loads: the link of an earlier one is dropped. */
  let loads = 0;
  onCleanup(() => loads++);

  async function load(withScripts: boolean): Promise<void> {
    const mine = ++loads;
    // The page on show goes at once, not when the new link is there.
    setFrame(null);
    setFailed(false);
    setScripts(withScripts);
    let url: string | undefined;
    try {
      url = (await props.refreshLink?.(props.attachment.id, 'attachment', { proxy: true }))?.url;
    } catch {
      // As without a link.
    }
    if (mine !== loads) return;
    if (url) setFrame({ url: htmlPreviewUrl(url, withScripts), scripts: withScripts });
    else setFailed(true);
  }
  onSettled(() => void load(false));

  function ask(): void {
    setPageTheme(document.documentElement.getAttribute('data-void-theme') ?? '');
    setAsking(true);
  }

  return (
    <div class="sf-doc">
      <div class="sf-html-bar">
        <span class="sf-html-bar__status" role="status">
          {scripts() ? 'Scripts are on in an isolated frame.' : 'Scripts are off, so some parts may not work.'}
        </span>
        <void-button
          size="sm"
          variant="outline"
          aria-haspopup={scripts() ? undefined : 'dialog'}
          ref={voidEvents('void-button', { 'void-click': () => (scripts() ? void load(false) : ask()) })}
        >
          {scripts() ? 'Turn off scripts' : 'Run scripts'}
        </void-button>
      </div>
      <Switch fallback={<Loading label={`Loading ${props.attachment.filename}`} />}>
        <Match when={failed()}>
          <DocumentFailed text="This file couldn't be loaded." onRetry={() => void load(scripts())} onDownload={props.onDownload} />
        </Match>
        <Match when={frame()} keyed>
          {(page) => (
            <iframe
              class="sf-html-frame"
              sandbox={page.scripts ? 'allow-scripts' : ''}
              referrerpolicy="no-referrer"
              src={page.url}
              title={props.attachment.filename}
            />
          )}
        </Match>
      </Switch>
      {/* The viewer around it is a media surface, which pales the status colors. With the page's theme on it, the dialog
          has the page's own colors. To be dropped with the Voidable release that has wi_cecc892b. */}
      <void-dialog
        size="sm"
        data-void-theme={pageTheme()}
        open={asking() || undefined}
        ref={voidEvents('void-dialog', {
          // Not for the lightbox around it, which has events of the same names.
          'void-open': (e) => e.stopPropagation(),
          'void-close': (e) => {
            e.stopPropagation();
            setAsking(false);
          },
        })}
      >
        <void-dialog-title class="sf-html-ask__heading">
          <span class="sf-html-ask__title">
            <svg class="sf-html-ask__icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
              <path d="M12 3.5 22 20.5H2Z M12 10v5 M12 17.6v.4" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
            Run scripts in this file?
          </span>
        </void-dialog-title>
        <void-dialog-description>
          A harmful file could show you a fake sign-in page or send you to another website. Don't type a
          password into it.
        </void-dialog-description>
        <void-dialog-body>
          <div class="sf-html-ask__file">
            <FileName name={props.attachment.filename} />
            <Show when={props.sender}>{(sender) => <span class="sf-html-ask__sender">{sentBy(sender())}</span>}</Show>
          </div>
        </void-dialog-body>
        <void-dialog-actions class="sf-html-ask__actions">
          <void-button
            variant="outline"
            autofocus
            ref={voidEvents('void-button', { 'void-click': () => setAsking(false) })}
          >
            Keep scripts off
          </void-button>
          <void-button
            variant="filled"
            color="caution"
            ref={voidEvents('void-button', {
              'void-click': () => {
                setAsking(false);
                void load(true);
              },
            })}
          >
            Run scripts
          </void-button>
        </void-dialog-actions>
      </void-dialog>
    </div>
  );
}

export interface DocumentContentProps extends TextRendering {
  attachment: Attachment;
  kind: DocumentKind;
  /** Who sent the file, for the question before an HTML file's scripts run. */
  sender?: ViewerSender;
  refreshLink?: RefreshLink;
  /** Saves the file, for the Download offered when it can't be shown. */
  onDownload: () => void;
  /** Called before a link in a Markdown file takes the reader to a channel or message. */
  onLeave: () => void;
}

type Load = { state: 'loading' } | { state: 'failed' } | { state: 'ready'; data: ArrayBuffer };

/** Fetches a file's bytes through a link the daemon serves, with one fresh link if the first fails. */
export async function fetchBytes(
  attachment: Attachment,
  refreshLink: RefreshLink | undefined,
  signal?: AbortSignal,
): Promise<ArrayBuffer> {
  for (let attempt = 0; attempt < 2; attempt++) {
    const link = (await refreshLink?.(attachment.id, 'attachment', { proxy: true })) ?? (attempt === 0 ? { url: attachment.url } : null);
    signal?.throwIfAborted();
    if (!link?.url) break;
    try {
      // Scope serves the link from its own origin and needs its session cookie; another origin gets none.
      const res = await fetch(link.url, { credentials: 'same-origin', signal });
      if (res.ok) return await res.arrayBuffer();
    } catch {
      signal?.throwIfAborted();
      // Try once more with a new link.
    }
  }
  throw new Error('could not fetch the file');
}

/**
 * One document, large. What the viewer shows below its bar, in a gallery's lightbox or in the viewer of its own. An
 * HTML file is a page the server sends to a frame; the others are fetched and drawn here.
 */
export function DocumentContent(props: DocumentContentProps) {
  return (
    <Show when={props.kind === 'html'} fallback={<FetchedDocument {...props} />}>
      <HtmlDocument attachment={props.attachment} sender={props.sender} refreshLink={props.refreshLink} onDownload={props.onDownload} />
    </Show>
  );
}

/** A document fetched when it mounts, then drawn by the renderer of its kind. */
function FetchedDocument(props: DocumentContentProps) {
  const [load, setLoad] = createSignal<Load>({ state: 'loading' });
  let disposed = false;
  onCleanup(() => (disposed = true));

  async function fetchFile(): Promise<void> {
    setLoad({ state: 'loading' });
    let data: ArrayBuffer;
    try {
      data = await fetchBytes(props.attachment, props.refreshLink);
    } catch {
      if (!disposed) setLoad({ state: 'failed' });
      return;
    }
    if (!disposed) setLoad({ state: 'ready', data });
  }
  onSettled(() => void fetchFile());

  return (
    <Switch>
      <Match when={load().state === 'loading'}>
        <Loading label={`Loading ${props.attachment.filename}`} />
      </Match>
      <Match when={load().state === 'failed'}>
        <DocumentFailed text="This file couldn't be loaded." onRetry={() => void fetchFile()} onDownload={props.onDownload} />
      </Match>
      <Match when={(() => { const l = load(); return l.state === 'ready' ? l.data : undefined; })()}>
        {(data) => (
          <Switch>
            <Match when={props.kind === 'markdown'}>
              <MarkdownDocument
                text={new TextDecoder('utf-8').decode(data())}
                renderText={props.renderText}
                renderCode={props.renderCode}
                onNavigateDeepLink={
                  props.onNavigateDeepLink &&
                  ((target) => {
                    props.onLeave();
                    props.onNavigateDeepLink!(target);
                  })
                }
              />
            </Match>
            <Match when={props.kind === 'pdf'}>
              <PdfDocument data={data()} onDownload={props.onDownload} />
            </Match>
            <Match when={props.kind === 'docx'}>
              <DocxDocument data={data()} onDownload={props.onDownload} />
            </Match>
          </Switch>
        )}
      </Match>
    </Switch>
  );
}

export interface DocumentViewerProps extends TextRendering {
  attachment: Attachment;
  kind: DocumentKind;
  sender?: ViewerSender;
  refreshLink?: RefreshLink;
  onClose: () => void;
}

/**
 * The full-window viewer of one document, for a Voidable without `void-lightbox` (an older Scope's): the image
 * viewer's dialog, with the document in place of the picture. Mounted to open it; it calls onClose when it should go.
 */
export default function DocumentViewer(props: DocumentViewerProps) {
  let dialog!: HTMLDialogElement;
  let save!: HTMLAnchorElement;
  let closeButton!: HTMLButtonElement;
  const [download, setDownload] = createSignal<{ url?: string; urlExpiresAt?: string }>({});
  let disposed = false;
  onCleanup(() => (disposed = true));

  async function freshDownload(): Promise<boolean> {
    const next = (await props.refreshLink?.(props.attachment.id, 'attachment')) ?? null;
    if (disposed || !next) return false;
    setDownload(next);
    return true;
  }

  let following = false;
  /** Saves the file from a link that works now. */
  async function saveFile(): Promise<void> {
    if (isLinkExpired(download())) {
      if (!(await freshDownload())) return;
      // The new link is written to the anchor when Solid flushes: before it is followed.
      flush();
    }
    following = true;
    save.click();
    following = false;
  }

  onSettled(() => {
    dialog.showModal();
    // As in the image viewer, the focus starts on Close.
    closeButton.focus();
    void freshDownload();
  });

  function close(): void {
    if (dialog.open) dialog.close();
    props.onClose();
  }

  return (
    <dialog
      class="void-image-viewer sf-doc-viewer"
      data-void-surface="media"
      aria-label={`${props.attachment.filename}`}
      onCancel={(e: Event) => {
        e.preventDefault();
        close();
      }}
      // Native, as before: a press inside the document may stop its propagation before Solid's delegated listener.
      ref={[
        (el: HTMLDialogElement) => (dialog = el),
        domEvent('click', (e) => {
          const target = e.target as Element;
          // Outside the document, as in the image viewer.
          if (target.matches('.void-image-viewer-body')) close();
          // A link to a channel or an entity has taken the reader there: the viewer goes with the message list.
          else if (target.closest('.sf-channel-ref--link, .sf-entity-pill')) close();
        }),
      ]}
    >
      <div class="void-image-viewer-bar">
        <div class="void-image-viewer-header">
          <Show
            when={props.sender}
            fallback={
              <void-image-header class="sf-viewer-header">
                <span class="sf-viewer-header__who">
                  <span class="sf-viewer-header__file sf-viewer-header__file--title">{props.attachment.filename}</span>
                </span>
              </void-image-header>
            }
          >
            {(sender) => <ViewerHeader sender={sender()} file={props.attachment.filename} />}
          </Show>
        </div>
        <a
          ref={save}
          class="void-image-viewer-download"
          href={download().url ?? ''}
          download={props.attachment.filename}
          aria-label={`Download ${props.attachment.filename}`}
          onClick={(e: MouseEvent) => {
            if (following || !isLinkExpired(download())) return;
            e.preventDefault();
            void saveFile();
          }}
        />
        <button ref={closeButton} type="button" class="void-image-viewer-close" aria-label="Close" onClick={close} />
      </div>
      <div class="void-image-viewer-body sf-doc-viewer__body">
        <DocumentContent
          attachment={props.attachment}
          kind={props.kind}
          sender={props.sender}
          refreshLink={props.refreshLink}
          renderText={props.renderText}
          renderCode={props.renderCode}
          onNavigateDeepLink={props.onNavigateDeepLink}
          onDownload={() => void saveFile()}
          onLeave={close}
        />
      </div>
    </dialog>
  );
}
