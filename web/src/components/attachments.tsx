// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, flush, onCleanup, onSettled, untrack, type Accessor } from 'solid-js';
import { Dynamic, type JSX } from '@solidjs/web';
import type { Attachment, AttachmentDisposition, AttachmentUrl, User } from '@workfort/sharkfin-client';
import { REMOVED_TEXT, attachmentKind, isLinkExpired, needsFullPreload } from '../lib/attachments';
import type { DeepLinkTarget } from '../lib/deeplink';
import { viewableKind, type DocumentKind } from '../lib/documents';
import { formatDateLabel, formatFullTimestamp, formatTime } from '../lib/date';
import { flattenBlocks, parseMarkdown } from '../lib/markdown';
import { trackPlayer } from '../lib/media-remote';
import { modelPicture } from '../lib/model-pictures';
import { formatBytes, MAX_MODEL_BYTES, modelFormat, posterUrl, type ModelFormat } from '../lib/models';
import { poolVideo, type VideoSlot } from '../lib/video-pool';
import { prefersNativeVideoFullscreen, redirectVideoFullscreen, videoControlsList } from '../lib/video-fullscreen';
import { domEvent, voidEvents } from '../lib/void-events';
import type { AttachmentShares } from '../stores/attachment-shares';
import { IdentityBadge } from './identity-badge';
import { SenderAvatar, senderName } from './sender-avatar';
import { inertRichText } from './inert-rich-text';
import { InlineNodes, type RenderCode, type RenderText } from './markdown-content';

/**
 * Gets a fresh signed link, or null if there is none to be had. Never rejects. With `proxy`, a link through the
 * daemon that the page can fetch() (the document viewer reads files that way).
 */
export type RefreshLink = (
  id: string,
  disposition: AttachmentDisposition,
  opts?: { proxy?: boolean },
) => Promise<AttachmentUrl | null>;

type Link = Pick<Attachment, 'url' | 'urlExpiresAt'>;

/** Fresh links tried in a row for a file that doesn't load, before saying so. */
const MAX_REFRESHES = 3;

interface FileProps {
  attachment: Attachment;
  refreshLink?: RefreshLink;
  /** Public links; without it none are offered. */
  shares?: AttachmentShares;
}

/**
 * In the bar of the large view: opens the dialog of a file's public link, for those who may make one and wherever
 * there is one to copy. A file's card has it in its options menu.
 */
function ShareButton(props: Pick<FileProps, 'attachment' | 'shares'>) {
  return (
    <Show when={props.shares?.offered(props.attachment.id)}>
      <void-button
        size="sm"
        class="sf-share-button"
        variant="outline"
        aria-haspopup="dialog"
        aria-label={`Public link for ${props.attachment.filename}`}
        ref={voidEvents('void-button', { 'void-click': () => props.shares?.open(props.attachment) })}
      >
        Public link
      </void-button>
    </Show>
  );
}

/**
 * The options menu inside a file's card, for what is not worth a button of its own: its public link, and Download
 * where the card has no button for it. Not there without any.
 */
function FileOptionsMenu(props: Pick<FileProps, 'attachment' | 'shares'> & { onDownload?: () => void }) {
  const shared = () => !!props.shares?.offered(props.attachment.id);
  return (
    <Show when={!!props.onDownload || shared()}>
      <void-dropdown-menu
        class="sf-file-options"
        align="end"
        ref={voidEvents('void-dropdown-menu', {
          'void-select': (e) => {
            if (e.detail?.value === 'share') props.shares?.open(props.attachment);
            else if (e.detail?.value === 'download') props.onDownload?.();
          },
        })}
      >
        <void-dropdown-menu-trigger>
          <void-button size="sm" variant="ghost" aria-label={`More options for ${props.attachment.filename}`}>
            <svg class="sf-file-options__icon" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <circle cx="8" cy="3" r="1.5" />
              <circle cx="8" cy="8" r="1.5" />
              <circle cx="8" cy="13" r="1.5" />
            </svg>
          </void-button>
        </void-dropdown-menu-trigger>
        <void-dropdown-menu-content>
          <Show when={props.onDownload}>
            <void-dropdown-menu-item value="download">Download</void-dropdown-menu-item>
          </Show>
          <Show when={shared()}>
            <void-dropdown-menu-item value="share">Public link</void-dropdown-menu-item>
          </Show>
        </void-dropdown-menu-content>
      </void-dropdown-menu>
    </Show>
  );
}

/**
 * The link an image or player uses. It is kept for as long as it works: history
 * carries newly signed links each time, and changing to them would reload the media.
 */
function createInlineLink(attachment: Accessor<Attachment>, refreshLink: RefreshLink | undefined, reload: () => void) {
  const pick = (): Link => ({ url: attachment().url, urlExpiresAt: attachment().urlExpiresAt });
  const [link, setLink] = createSignal<Link>(untrack(pick));
  const [failed, setFailed] = createSignal(false);
  let refreshes = 0;
  let loadError = false;
  let busy = false;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });

  // A new link from history is taken once the one in use has expired. Only the attachment is tracked, and only a link
  // that works is taken: an effect that also follows the link it sets would run again for ever on an expired one.
  createEffect(
    pick,
    (next) => {
      const cur = untrack(link);
      if (isLinkExpired(next) || !isLinkExpired(cur)) return;
      if (next.url !== cur.url || next.urlExpiresAt !== cur.urlExpiresAt) setLink(next);
    },
    { defer: true },
  );

  async function refresh(): Promise<void> {
    // One failure can be reported twice: by the component and by the media element.
    if (busy) return;
    if (loadError && refreshes >= MAX_REFRESHES) {
      setFailed(true);
      return;
    }
    if (loadError) refreshes++;
    busy = true;
    const before = link().url;
    const next = (await refreshLink?.(attachment().id, 'inline')) ?? null;
    busy = false;
    if (disposed) return;
    if (next && next.url !== before) {
      loadError = false;
      setLink(next);
    } else if (loadError) {
      // The link is still the valid one, so it isn't what is wrong.
      setFailed(true);
    }
  }

  return {
    link,
    failed,
    expiring: () => void refresh(),
    loadFailed: () => {
      loadError = true;
      void refresh();
    },
    loaded: () => {
      refreshes = 0;
      loadError = false;
      setFailed(false);
    },
    async retry(): Promise<void> {
      if (busy) return;
      busy = true;
      refreshes = 0;
      const before = link().url;
      const next = (await refreshLink?.(attachment().id, 'inline')) ?? null;
      busy = false;
      if (disposed) return;
      loadError = false;
      setFailed(false);
      if (next && next.url !== before) setLink(next);
      else reload();
    },
  };
}

/**
 * Saves a file from a link under its own name, through a link pressed in the page: in the same window, without
 * target="_blank", so that Scope Desktop and Android see the navigation and download it. The link is placed in `into`,
 * which must not be inert (in an open lightbox, the lightbox).
 */
function saveFile(url: string, filename: string, into: Element): void {
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.hidden = true;
  into.append(a);
  a.click();
  a.remove();
}

/** Stands in for a file that a cleanup removed: with nothing to open, download or share. */
export function RemovedAttachment(props: { attachment: Attachment }) {
  const when = () => props.attachment.removal?.removedAt;
  return (
    <div class="sf-removed-file" title={when() ? `Removed on ${formatFullTimestamp(when()!)}` : undefined}>
      {REMOVED_TEXT}
    </div>
  );
}

/** A file with its name, size and download link, and with `shares` its options, all in one card. */
function FileDownload(props: FileProps) {
  let chip!: HTMLElement & { updateComplete?: Promise<unknown> };
  // Inline files arrive with a link that opens them rather than downloading them.
  const [link, setLink] = createSignal<Link>(
    untrack(() =>
      props.attachment.inline
        ? {}
        : { url: props.attachment.url, urlExpiresAt: props.attachment.urlExpiresAt },
    ),
  );
  const [error, setError] = createSignal('');
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });

  async function refresh(): Promise<boolean> {
    const next = (await props.refreshLink?.(props.attachment.id, 'attachment')) ?? null;
    if (disposed || !next) return false;
    setLink(next);
    return true;
  }

  onSettled(() => {
    if (props.attachment.inline) void refresh();
  });

  // Options are looked up as the pointer comes, so the part joins a chip that is already there: one replaced then would
  // lose the press that follows. It is added by hand because the chip moves it to a place of its own, where Solid would
  // not look for it.
  const actions = (
    <void-file-chip-actions>
      <FileOptionsMenu attachment={props.attachment} shares={props.shares} />
    </void-file-chip-actions>
  ) as HTMLElement;
  createEffect(
    () => !!props.shares?.offered(props.attachment.id),
    (offered) => {
      // Every look-up comes through here: moving a part that is there would take the focus out of its open menu.
      if (!offered) actions.remove();
      else if (!chip.contains(actions)) chip.append(actions);
    },
  );

  let following = false;
  async function download(): Promise<void> {
    if (!(await refresh())) {
      if (!disposed) setError("Couldn't get this file. Try again.");
      return;
    }
    setError('');
    // The chip gets the new link when Solid flushes; then it renders it.
    flush();
    await chip.updateComplete;
    following = true;
    chip.querySelector<HTMLAnchorElement>('a[href]')?.click();
    following = false;
  }

  return (
    <void-file-chip
      ref={[
        (el: HTMLElement) => {
          chip = el;
        },
        voidEvents('void-file-chip', {
          'void-expire': () => void refresh(),
          'void-retry': () => void download(),
        }),
        // Native, as before: on the chip itself, around the chip's own handling of its link.
        domEvent('click', (e) => {
          // A link can be stale here when the timer behind void-expire slept with the computer.
          if (following || !(e.target as Element).closest('a[href]') || !isLinkExpired(link())) return;
          e.preventDefault();
          void download();
        }),
      ]}
      name={props.attachment.filename}
      bytes={props.attachment.sizeBytes}
      type={props.attachment.contentType}
      href={link().url ?? ''}
      expires={link().urlExpiresAt ?? ''}
      error={error()}
    />
  );
}

type DocumentViewerModule = typeof import('./document-viewer');
let documentViewer: Promise<DocumentViewerModule> | undefined;
/** The document viewer, loaded the first time a document is opened (not Solid's lazy(), which is bigger). */
function loadDocumentViewer(): Promise<DocumentViewerModule> {
  documentViewer ??= import('./document-viewer').catch((err: unknown) => {
    documentViewer = undefined;
    throw err;
  });
  return documentViewer;
}

/**
 * Whether documents can open in the gallery of their message: the page's `void-image` and `void-lightbox` share one
 * lightbox (Voidable 0.32 and later). With an older Scope's Voidable this build's `void-lightbox` may be there beside
 * that Voidable's `void-image`, which doesn't browse to it: each document then opens in a viewer of its own.
 */
function hasLightbox(): boolean {
  if (typeof customElements === 'undefined') return false;
  const image = customElements.get('void-image');
  const lightbox = customElements.get('void-lightbox');
  return !!image && !!lightbox && Object.getPrototypeOf(image) === Object.getPrototypeOf(lightbox);
}

/**
 * Whether a video can open in the gallery of its message by itself: the page's `void-player` is a lightbox element as
 * `void-lightbox` is (Voidable 0.42 and later), so `<void-player lightbox-group>` browses with the group's pictures and
 * documents. An older Scope's Voidable has a `void-player` that only plays.
 */
export function hasPlayerLightbox(): boolean {
  if (typeof customElements === 'undefined') return false;
  const player = customElements.get('void-player');
  const lightbox = customElements.get('void-lightbox');
  return !!player && !!lightbox && Object.getPrototypeOf(player) === Object.getPrototypeOf(lightbox);
}

type LightboxHost = HTMLElement & { open: boolean };

/** Closes the lightbox an element is shown in, whichever element of the gallery it was opened from. */
function closeLightbox(inside: Element): void {
  const host = inside.closest('dialog')?.parentElement?.closest<LightboxHost>('void-image, void-lightbox, void-player');
  if (host) host.open = false;
}

/** What a gallery item does with a press on the lightbox's Download while it is on show. */
type DownloadHandler = (e: CustomEvent<{ href: unknown }>) => void;

/** What an item of a message's gallery other than a picture (a document, a video) gets from the message. */
interface MessageGallery {
  group: string;
  open: boolean;
  onOpen: (open: boolean) => void;
  downloadLink?: Link;
  onDownload: DownloadHandler;
}

interface DocumentFileProps extends FileProps {
  kind: DocumentKind;
  sender?: ViewerSender;
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  /** The message's gallery, when the page's Voidable can show a document in it. */
  gallery?: MessageGallery;
}

/** The header of the large view of a document: who sent it, and the file; without a sender, the file alone. */
function DocumentHeader(props: { sender?: ViewerSender; file: string; part: 'image' | 'lightbox'; action?: () => JSX.Element }) {
  return (
    <Show
      when={props.sender}
      fallback={
        <Dynamic component={`void-${props.part}-header`} class="sf-viewer-header">
          <span class="sf-viewer-header__who">
            <span class="sf-viewer-header__file sf-viewer-header__file--title">
              <FileName name={props.file} />
            </span>
          </span>
          {props.action?.()}
        </Dynamic>
      }
    >
      {(sender) => <ViewerHeader sender={sender()} file={props.file} part={props.part} action={props.action} />}
    </Show>
  );
}

/**
 * A Markdown, PDF, Word or HTML file: its card, with View and Download in it. Its name opens it too. With a Voidable that
 * has `void-lightbox` it is an item of the message's gallery, browsed with its pictures and other documents;
 * otherwise it opens in a viewer of its own.
 */
function DocumentFile(props: DocumentFileProps) {
  let box!: HTMLDivElement;
  let view!: HTMLElement;
  let lightbox: LightboxHost | undefined;
  // Fixed for the card's life: the elements on the page don't change their kind.
  const gallery = untrack(() => !!props.gallery) && hasLightbox();
  /** Without the gallery: whether the document's own viewer is open. */
  const [open, setOpen] = createSignal(false);
  /** In the gallery: whether its content is mounted. From when it is first shown until the gallery closes. */
  const [shown, setShown] = createSignal(false);
  const [viewer, setViewer] = createSignal<DocumentViewerModule | null>(null);
  const [error, setError] = createSignal('');
  let returnTo: HTMLElement | null = null;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });

  function loadViewer(onFail: () => void): void {
    if (viewer()) return;
    loadDocumentViewer().then(
      (m) => !disposed && setViewer(() => m),
      () => !disposed && onFail(),
    );
  }

  // The content goes when the gallery closes; while it is open, browsing away keeps it as it was (a zoomed PDF).
  if (gallery) {
    createEffect(
      () => props.gallery?.open,
      (isOpen) => {
        if (!isOpen) setShown(false);
      },
      { defer: true },
    );
  }

  function show(): void {
    if (gallery) {
      if (lightbox) lightbox.open = true;
      return;
    }
    const active = document.activeElement;
    returnTo = active instanceof HTMLElement && active !== document.body ? active : null;
    setOpen(true);
    loadViewer(() => setOpen(false));
  }
  function hide(): void {
    setOpen(false);
    // Back to what opened it; after a press on the name, which can't hold the focus, to View.
    (returnTo?.isConnected ? returnTo : view).focus();
    returnTo = null;
  }

  async function download(): Promise<void> {
    const link = (await props.refreshLink?.(props.attachment.id, 'attachment')) ?? null;
    if (disposed) return;
    if (!link?.url) {
      setError("Couldn't get this file. Try again.");
      return;
    }
    setError('');
    // In the open lightbox, the one part of the page that isn't inert.
    saveFile(link.url, props.attachment.filename, lightbox?.querySelector('void-lightbox-content') ?? box);
  }

  const shareInViewer = () => <ShareButton attachment={props.attachment} shares={props.shares} />;
  const viewButton = (
    <void-button
      ref={[
        (el: HTMLElement) => {
          view = el;
        },
        voidEvents('void-button', { 'void-click': () => !gallery && show() }),
      ]}
      size="sm"
      variant="outline"
      aria-haspopup="dialog"
      aria-label={`View ${props.attachment.filename}`}
    >
      View
    </void-button>
  );

  return (
    <div ref={box} class="sf-doc-file" data-document={props.kind}>
      <void-file-chip
        name={props.attachment.filename}
        bytes={props.attachment.sizeBytes}
        type={props.attachment.contentType}
        error={error()}
        ref={[
          voidEvents('void-file-chip', { 'void-retry': () => void download() }),
          domEvent('click', (e) => {
            if ((e.target as Element).closest('.void-file-chip-name')) show();
          }),
        ]}
      />
      <div class="sf-doc-file__actions">
        {gallery ? (
            <void-lightbox
              ref={[
                (el: HTMLElement) => {
                  lightbox = el as LightboxHost;
                },
                voidEvents('void-lightbox', {
                  'void-open': () => props.gallery!.onOpen(true),
                  'void-close': () => props.gallery!.onOpen(false),
                  'void-show': () => {
                    setShown(true);
                    loadViewer(() => lightbox && closeLightbox(lightbox.querySelector('void-lightbox-content') ?? lightbox));
                  },
                  // An HTML file starts over when the reader comes back to it: its scripts don't go on unseen.
                  'void-hide': () => props.kind === 'html' && setShown(false),
                  'void-download': (e) => props.gallery!.onDownload(e),
                }),
              ]}
              lightbox-group={props.gallery!.group}
              label={props.attachment.filename}
              data-attachment={props.attachment.id}
              download-src={props.gallery!.downloadLink?.url ?? ''}
            >
              <void-lightbox-trigger>{viewButton}</void-lightbox-trigger>
              <DocumentHeader sender={props.sender} file={props.attachment.filename} part="lightbox" action={shareInViewer} />
              <void-lightbox-content
                class="sf-doc-lightbox"
                ref={domEvent('click', (e) => {
                  // A link to a channel or an entity has taken the reader there: the lightbox goes with the message list.
                  if ((e.target as Element).closest('.sf-channel-ref--link, .sf-entity-pill')) closeLightbox(e.currentTarget as Element);
                })}
              >
                <Show when={shown() && viewer()}>
                  {(m) => (
                    <Dynamic
                      component={m().DocumentContent}
                      attachment={props.attachment}
                      kind={props.kind}
                      sender={props.sender}
                      refreshLink={props.refreshLink}
                      renderText={props.renderText}
                      renderCode={props.renderCode}
                      onNavigateDeepLink={props.onNavigateDeepLink}
                      onDownload={() => void download()}
                      onLeave={() => lightbox && closeLightbox(lightbox.querySelector('void-lightbox-content') ?? lightbox)}
                    />
                  )}
                </Show>
              </void-lightbox-content>
            </void-lightbox>
        ) : (
          viewButton
        )}
        <void-button
          size="sm"
          variant="outline"
          aria-label={`Download ${props.attachment.filename}`}
          ref={voidEvents('void-button', { 'void-click': () => void download() })}
        >
          Download
        </void-button>
        <FileOptionsMenu attachment={props.attachment} shares={props.shares} />
      </div>
      <Show when={open() && viewer()}>
        {(m) => (
          <Dynamic
            component={m().default}
            attachment={props.attachment}
            kind={props.kind}
            sender={props.sender}
            refreshLink={props.refreshLink}
            renderText={props.renderText}
            renderCode={props.renderCode}
            onNavigateDeepLink={props.onNavigateDeepLink}
            onClose={hide}
          />
        )}
      </Show>
    </div>
  );
}

type ModelContentModule = typeof import('./model-content');
let modelContent: Promise<ModelContentModule> | undefined;
/** The 3D view, loaded the first time a model is opened. */
function loadModelContent(): Promise<ModelContentModule> {
  modelContent ??= import('./model-content').catch((err: unknown) => {
    modelContent = undefined;
    throw err;
  });
  return modelContent;
}

/** Whether a file shows as a 3D model: one the viewer can draw, on a page whose Voidable can show it large. */
function shownModel(a: Attachment): ModelFormat | null {
  return a.url && a.sizeBytes <= MAX_MODEL_BYTES && hasLightbox() ? modelFormat(a) : null;
}

interface ModelFileProps extends FileProps {
  format: ModelFormat;
  gallery: MessageGallery;
  sender?: ViewerSender;
  caption?: string;
}

/** The still picture of a model: `stored` beside the file on the server, or `drawn` here from the file. */
type ModelPicture =
  | { state: 'waiting' | 'drawing' | 'none' }
  | { state: 'stored'; url: string; link: Link }
  | { state: 'drawn'; url: string };

/**
 * A 3D model: a still picture, or a card with its format, that opens it in 3D in the message's gallery. The picture is
 * the one made when it was uploaded; without one (sent by the CLI or an agent) it is drawn here once, as the card comes
 * near. No 3D view stays in the message itself, however many models a channel has.
 */
function ModelFile(props: ModelFileProps) {
  let box!: HTMLDivElement;
  let lightbox!: LightboxHost;
  /** Whether its slide is on show, and with it the 3D view. */
  const [shown, setShown] = createSignal(false);
  const [content, setContent] = createSignal<ModelContentModule | null>(null);
  const [picture, setPicture] = createSignal<ModelPicture>({ state: 'waiting' });
  const [error, setError] = createSignal('');
  let disposed = false;
  const gone = new AbortController();
  let drawnUrl: string | undefined;
  let unwatch: (() => void) | undefined;
  onCleanup(() => {
    disposed = true;
    gone.abort();
    unwatch?.();
    if (drawnUrl) URL.revokeObjectURL(drawnUrl);
  });

  // The link in the message may lead to the object store, which knows nothing of the picture: one through the daemon.
  async function getStored(): Promise<void> {
    const link = (await props.refreshLink?.(props.attachment.id, 'attachment', { proxy: true })) ?? null;
    if (disposed) return;
    if (link?.url) setPicture({ state: 'stored', url: posterUrl(link.url), link });
    else drawWhenNear();
  }
  onSettled(() => void getStored());

  let refreshed = false;
  function pictureFailed(): void {
    const p = picture();
    // It loads as it comes into view, which can be after its link has expired. Otherwise the server has none.
    if (p.state === 'stored' && isLinkExpired(p.link) && !refreshed) {
      refreshed = true;
      void getStored();
    } else if (p.state === 'stored') drawWhenNear();
    else setPicture({ state: 'none' });
  }

  function drawWhenNear(): void {
    setPicture({ state: 'waiting' });
    if (typeof IntersectionObserver === 'undefined') {
      void drawPicture();
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        observer.disconnect();
        void drawPicture();
      },
      { root: box.closest('.sf-messages'), rootMargin: '200px' },
    );
    observer.observe(box);
    unwatch = () => observer.disconnect();
  }

  async function drawPicture(): Promise<void> {
    setPicture({ state: 'drawing' });
    const { attachment, refreshLink } = props;
    const drawn = await modelPicture(
      attachment.id,
      attachment.filename,
      async (signal) => (await loadDocumentViewer()).fetchBytes(attachment, refreshLink, signal),
      gone.signal,
    );
    if (disposed) return;
    if (drawn) drawnUrl = URL.createObjectURL(drawn);
    setPicture(drawnUrl ? { state: 'drawn', url: drawnUrl } : { state: 'none' });
  }
  const pictureSrc = () => {
    const p = picture();
    return 'url' in p ? p.url : undefined;
  };

  const close = () => closeLightbox(lightbox.querySelector('void-lightbox-content') ?? lightbox);

  async function download(): Promise<void> {
    const link = (await props.refreshLink?.(props.attachment.id, 'attachment')) ?? null;
    if (disposed) return;
    if (!link?.url) {
      setError("Couldn't get this file. Try again.");
      return;
    }
    setError('');
    // In the open lightbox, the one part of the page that isn't inert.
    saveFile(link.url, props.attachment.filename, box.ownerDocument.querySelector('dialog[open] void-lightbox-content') ?? box);
  }

  return (
    <div ref={box} class="sf-model" data-format={props.format}>
      <void-lightbox
        ref={[
          (el: HTMLElement) => {
            lightbox = el as LightboxHost;
          },
          voidEvents('void-lightbox', {
            'void-open': () => props.gallery.onOpen(true),
            'void-close': () => {
              setShown(false);
              props.gallery.onOpen(false);
            },
            'void-show': () => {
              setShown(true);
              if (content()) return;
              loadModelContent().then(
                (m) => !disposed && setContent(() => m),
                () => !disposed && close(),
              );
            },
            'void-hide': () => setShown(false),
            'void-download': (e) => props.gallery.onDownload(e),
          }),
        ]}
        lightbox-group={props.gallery.group}
        label={props.attachment.filename}
        data-attachment={props.attachment.id}
        download-src={props.gallery.downloadLink?.url ?? ''}
      >
        <void-lightbox-trigger>
          <button type="button" class="sf-model__preview" aria-haspopup="dialog" aria-label={`View ${props.attachment.filename} in 3D`}>
            <Switch>
              <Match when={pictureSrc()}>
                <img class="sf-model__poster" alt="" width="640" height="480" loading="lazy" onError={pictureFailed} src={pictureSrc()} />
              </Match>
              <Match when={picture().state === 'drawing'}>
                <void-spinner label={`Loading ${props.attachment.filename}`} />
              </Match>
              <Match when={picture().state === 'none'}>
                <svg class="sf-model__icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden="true">
                  <path d="M12 2.5 20.5 7v10L12 21.5 3.5 17V7zM3.5 7 12 11.5 20.5 7M12 11.5v10" />
                </svg>
              </Match>
            </Switch>
            <span class="sf-model__format" aria-hidden="true">
              {props.format.toUpperCase()}
            </span>
          </button>
        </void-lightbox-trigger>
        <DocumentHeader
          sender={props.sender}
          file={props.attachment.filename}
          part="lightbox"
          action={() => <ShareButton attachment={props.attachment} shares={props.shares} />}
        />
        <void-lightbox-content class="sf-model-lightbox">
          <Show when={shown() && content()}>
            {(m) => (
              <Dynamic
                component={m().ModelContent}
                attachment={props.attachment}
                format={props.format}
                refreshLink={props.refreshLink}
                onDownload={() => void download()}
              />
            )}
          </Show>
        </void-lightbox-content>
        <Show when={props.caption}>
          {(caption) => (
            <void-lightbox-caption class="sf-viewer-caption">
              <CaptionText text={caption()} />
            </void-lightbox-caption>
          )}
        </Show>
      </void-lightbox>
      <div class="sf-model__bar">
        <span class="sf-model__name" title={props.attachment.filename}>
          {props.attachment.filename}
        </span>
        <span class="sf-model__size">{formatBytes(props.attachment.sizeBytes)}</span>
        <FileOptionsMenu attachment={props.attachment} shares={props.shares} onDownload={() => void download()} />
      </div>
      <Show when={error()}>
        <span class="sf-model__error" role="status">
          {error()}
        </span>
      </Show>
    </div>
  );
}

const FAILED_TEXT = {
  image: "This image couldn't be loaded.",
  video: "This video couldn't be played here.",
  audio: "This audio file couldn't be played here.",
};

/** In place of media that doesn't load: what happened, the file itself, and a way to try again. */
function MediaFailed(props: FileProps & { kind: keyof typeof FAILED_TEXT; onRetry: () => void }) {
  return (
    <div class="sf-media-failed">
      <FileDownload attachment={props.attachment} refreshLink={props.refreshLink} />
      <div class="sf-media-failed__note">
        <span role="status">{FAILED_TEXT[props.kind]}</span>
        <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onRetry() })}>
          Try again
        </void-button>
      </div>
    </div>
  );
}

/** Who sent a message, for the top of the large view. */
export interface ViewerSender {
  name: string;
  type?: string;
  /** Live record from the users store, if listed. */
  user?: User;
  sentAt: string;
}

/** The day and time a sender's message came. */
export function sentWhen(sender: ViewerSender): string {
  const day = formatDateLabel(sender.sentAt);
  const time = formatTime(sender.sentAt);
  return day && time ? `${day} at ${time}` : time;
}

/** A file's name on one line. A long one is cut in the middle, so that what kind of file it is stays in view. */
export function FileName(props: { name: string }) {
  const cut = () => Math.max(0, props.name.length - 10);
  return (
    <span class="sf-file-name" title={props.name}>
      <span class="sf-file-name__start">{props.name.slice(0, cut())}</span>
      <span class="sf-file-name__end">{props.name.slice(cut())}</span>
    </span>
  );
}

/** Avatar, name and time of the sender, as the large view shows them above the picture or document. */
export function ViewerHeader(props: {
  sender: ViewerSender;
  file?: string;
  part?: 'image' | 'lightbox' | 'player';
  /** A control for the file, beside who sent it. */
  action?: () => JSX.Element;
}) {
  return (
    <Dynamic component={`void-${props.part ?? 'image'}-header`} class="sf-viewer-header">
      {/* The name beside it says who it is. */}
      <SenderAvatar username={props.sender.name} type={props.sender.type} user={props.sender.user} size="lg" aria-hidden="true" />
      <span class="sf-viewer-header__who">
        <span class="sf-viewer-header__name">
          <span class="sf-viewer-header__author">{senderName(props.sender.name, props.sender.type, props.sender.user)}</span>
          <IdentityBadge type={props.sender.type} />
        </span>
        <time class="sf-viewer-header__time" datetime={props.sender.sentAt}>
          {sentWhen(props.sender)}
        </time>
        <Show when={props.file}>
          {(file) => (
            <span class="sf-viewer-header__file">
              <FileName name={file()} />
            </span>
          )}
        </Show>
      </span>
      {props.action?.()}
    </Dynamic>
  );
}

interface ImageProps extends FileProps {
  group: string;
  galleryOpen: boolean;
  onGalleryOpen: (open: boolean) => void;
  /** The link the viewer's Download saves the file from, once there is one. */
  downloadLink?: Link;
  sender?: ViewerSender;
  caption?: string;
  /** Controls the viewer shows beside the caption (a question's Select and Submit): see {@link ViewerCaption}. */
  actions?: ViewerActions;
  onDownload?: DownloadHandler;
}

/** What a phone shows of a caption with controls: one line, or everything (its whole text and the note). */
export interface CaptionFold {
  open: Accessor<boolean>;
  /** The text is longer than what shows of it. */
  cut: Accessor<boolean>;
  toggle: () => void;
}
/** Controls beside a caption, given how it is folded on a phone. */
export type ViewerActions = (fold: CaptionFold) => JSX.Element;

/**
 * A caption's text, its Markdown formatted. All in one inline run, which the line clamp needs, and with nothing
 * interactive: a link or mention past the clamp would take focus unseen.
 */
function CaptionText(props: { text?: string; scrolls?: boolean; ref?: (el: HTMLElement) => void }) {
  const text = createMemo(() => props.text ?? '');
  const nodes = createMemo(() => flattenBlocks(parseMarkdown(text())));
  return (
    // Reachable by keyboard while it scrolls.
    <span class="sf-viewer-caption__text" ref={(el) => props.ref?.(el)} tabindex={props.scrolls ? 0 : undefined}>
      <InlineNodes nodes={nodes()} renderText={inertRichText} inert />
    </span>
  );
}

/**
 * What the viewer shows below a picture or video: its caption and, for a question's option, the controls that answer
 * from the gallery. Voidable moves the caption element itself into the open viewer and back, so the controls keep their
 * state and handlers while the gallery is browsed. On a phone the caption is one line until it is unfolded
 * (#voidable#1933); it folds again once its slide leaves the viewer.
 */
function ViewerCaption(props: { caption?: string; actions?: ViewerActions }) {
  if (!props.actions) return <CaptionText text={props.caption} />;
  const [open, setOpen] = createSignal(false);
  const [cut, setCut] = createSignal(false);
  let label: HTMLElement | undefined;
  onSettled(() => {
    if (!label || typeof ResizeObserver === 'undefined') return;
    const el = label;
    const observer = new ResizeObserver(() => {
      if (el.getClientRects().length === 0) setOpen(false);
      else setCut(el.scrollHeight > el.clientHeight + 1);
    });
    observer.observe(el);
    return () => observer.disconnect();
  });
  return (
    <div class="sf-viewer-caption__row" data-open={open() ? 'true' : undefined}>
      <CaptionText text={props.caption} scrolls={open() && cut()} ref={(el) => (label = el)} />
      {props.actions({ open, cut, toggle: () => setOpen(!open()) })}
    </div>
  );
}

function ImageAttachment(props: ImageProps) {
  let img!: HTMLImageElement;
  const state = createInlineLink(() => props.attachment, props.refreshLink, () => {
    // WebKit reports the same failure again, without a request, unless the element lets go of the failed image first.
    const url = img.src;
    img.removeAttribute('src');
    img.src = url;
  });
  const [loaded, setLoaded] = createSignal(false);
  const [natural, setNatural] = createSignal<{ width: number; height: number } | null>(null);
  const size = () => {
    const { width, height } = props.attachment;
    if (!width || !height) return undefined;
    // The server reports a rotated photo's size as stored, the browser shows it upright.
    const n = natural();
    return n && n.width > n.height !== width > height && n.width !== n.height ? n : { width, height };
  };
  const ratio = () => {
    const s = size();
    return s && s.width / s.height;
  };
  // Inside a hidden element an open lightbox would be invisible and still hold the page.
  const showFailed = () => state.failed() && !props.galleryOpen;
  // A picture that is showing doesn't need its link any more, except for the lightbox's download button.
  const expires = () => (!loaded() || props.galleryOpen ? (state.link().urlExpiresAt ?? '') : '');

  return (
    <>
      <void-image
        class={size() ? 'sf-media' : 'sf-media sf-media--unsized'}
        style={{ display: showFailed() ? 'none' : undefined, '--sf-media-ratio': ratio() }}
        lightbox-group={props.group}
        data-attachment={props.attachment.id}
        download-src={props.downloadLink?.url ?? ''}
        expires={expires()}
        ref={voidEvents('void-image', {
          'void-expire': (e) => (e.detail.reason === 'error' ? state.loadFailed() : state.expiring()),
          'void-open': () => props.onGalleryOpen(true),
          'void-close': () => props.onGalleryOpen(false),
          'void-download': (e) => props.onDownload?.(e),
        })}
      >
        <img
          ref={img}
          alt={props.attachment.filename}
          width={size()?.width}
          height={size()?.height}
          loading="lazy"
          onLoad={() => {
            setLoaded(true);
            setNatural({ width: img.naturalWidth, height: img.naturalHeight });
            state.loaded();
          }}
          onError={() => {
            setLoaded(false);
            state.loadFailed();
          }}
          src={state.link().url}
        />
        {/* With the file's name, as a document's: the bar stays where it is while the gallery is browsed. */}
        <Show when={props.sender}>{(sender) => (
          <ViewerHeader
            sender={sender()}
            file={props.attachment.filename}
            action={() => <ShareButton attachment={props.attachment} shares={props.shares} />}
          />
        )}</Show>
        <Show when={props.caption || props.actions}>
          <void-image-caption class="sf-viewer-caption">
            <ViewerCaption caption={props.caption} actions={props.actions} />
          </void-image-caption>
        </Show>
      </void-image>
      <Show when={showFailed()}>
        <MediaFailed
          kind="image"
          attachment={props.attachment}
          refreshLink={props.refreshLink}
          onRetry={() => void state.retry()}
        />
      </Show>
    </>
  );
}

/** One observer for the clips of a scroll pane (null: the viewport), and who to tell about each. */
interface NearWatcher {
  observer: IntersectionObserver;
  targets: Map<Element, (near: boolean) => void>;
}
const watchers = new Map<Element | null, NearWatcher>();

/**
 * Tells `onNear` when `target` comes into view in `root`, and when it leaves. Browsers call the observers of one frame
 * in any order, and the pool gives its slots to the last clips that ask: the clips of a pane share one observer, which
 * tells the leaving clips first (their slots are free then), and the entering ones in document order, so the newest
 * in view hold the slots. Returns a function that stops watching.
 */
function watchNear(target: Element, root: Element | null, onNear: (near: boolean) => void): () => void {
  let watcher = watchers.get(root);
  if (!watcher) {
    const targets: NearWatcher['targets'] = new Map();
    const observer = new IntersectionObserver(
      (entries) => {
        // A target can have several entries, oldest first: the last one counts.
        const latest = new Map(entries.map((e) => [e.target, e.isIntersecting]));
        const changed = [...latest.keys()].filter((t) => targets.has(t));
        const entering = changed
          .filter((t) => latest.get(t))
          .sort((x, y) => {
            if (x === y) return 0;
            return x.compareDocumentPosition(y) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1;
          });
        for (const t of changed) if (!latest.get(t)) targets.get(t)?.(false);
        for (const t of entering) targets.get(t)?.(true);
      },
      { root, rootMargin: '0px' },
    );
    watcher = { observer, targets };
    watchers.set(root, watcher);
  }
  const { observer, targets } = watcher;
  targets.set(target, onNear);
  observer.observe(target);
  return () => {
    observer.unobserve(target);
    targets.delete(target);
    if (targets.size > 0) return;
    observer.disconnect();
    if (watchers.get(root)?.observer === observer) watchers.delete(root);
  };
}

/**
 * Puts an inline video in the pool of live pipelines (see `video-pool.ts`): the pool sets and takes away its `src`,
 * from `url`, while the clip is near the viewport (or wanted) and holds a slot. `watch` is the element whose place in
 * the list says whether it is near; in a page without IntersectionObserver every clip counts as near.
 */
function createPooledVideo(video: () => HTMLVideoElement, watch: () => Element, url: Accessor<string | undefined>) {
  let slot: VideoSlot | undefined;
  const [live, setLive] = createSignal(false);
  const [pooled, setPooled] = createSignal(false);
  onSettled(() => {
    const s = poolVideo(video(), () => untrack(url), setLive);
    slot = s;
    setPooled(true);
    let unwatch: (() => void) | undefined;
    if (typeof IntersectionObserver === 'undefined') s.setNear(true);
    else {
      const target = watch();
      unwatch = watchNear(target, target.closest('.sf-messages'), (near) => s.setNear(near));
    }
    return () => {
      unwatch?.();
      s.dispose();
      slot = undefined;
      setPooled(false);
    };
  });
  // A fresh link: a clip that holds a slot changes to it.
  createEffect(url, () => slot?.refresh(), { defer: true });
  /** Plays a clip that let go of its src: it takes a slot back, and carries on from where it was. */
  function resume(): void {
    const s = slot;
    if (!s?.claim()) return;
    void Promise.resolve(video().play()).catch(() => {});
  }
  return {
    slot: () => slot,
    /** Whether the clip has no src on purpose: what its element reports then is no failure. */
    released: () => !!slot?.released(),
    /**
     * Over a clip without a src, whose own controls can't play it: a play button that takes a slot back. In the
     * player, after its video, so the player's own Expand stays above it.
     */
    Resume: (props: { label: string }) => (
      <Show when={pooled() && !live()}>
        <button
          type="button"
          class="sf-video-resume"
          aria-label={`Play ${props.label}`}
          onClick={(e) => {
            e.stopPropagation();
            resume();
          }}
        />
      </Show>
    ),
  };
}

/** What a question's pictures share: one viewer, and the download links for all of them while it is open. */
export interface QuestionGallery {
  open: Accessor<boolean>;
  setOpen: (open: boolean) => void;
  link: (id: string) => Link | undefined;
  save: (attachment: Attachment) => Promise<void>;
}

/**
 * The viewer of a question's pictures, as a message's gallery: browsing to the next picture keeps it open, so every
 * picture has its download link, and Download saves into the open dialog (`viewer`), the one part of the page not inert.
 */
export function createQuestionGallery(
  ids: Accessor<string[]>,
  refreshLink: RefreshLink | undefined,
  viewer: () => Element,
): QuestionGallery {
  const [open, setOpen] = createSignal(false);
  const downloads = createDownloadLinks(ids, open, refreshLink);
  return {
    open,
    setOpen,
    link: downloads.link,
    async save(attachment) {
      const link = await downloads.fresh(attachment.id);
      if (link?.url) saveFile(link.url, attachment.filename, viewer());
    },
  };
}

/** A question option's picture: shown large enough to compare, opens in the question's viewer. */
export function QuestionImage(props: {
  attachment: Attachment;
  group: string;
  gallery: QuestionGallery;
  refreshLink?: RefreshLink;
  sender?: ViewerSender;
  caption?: string;
  /** Controls beside the caption in the viewer: Select or Submit for the option this is the media of. */
  actions?: ViewerActions;
}) {
  return (
    <Show when={!props.attachment.removal} fallback={<RemovedAttachment attachment={props.attachment} />}>
      <div class="sf-question__image">
        <ImageAttachment
          attachment={props.attachment}
          group={props.group}
          galleryOpen={props.gallery.open()}
          onGalleryOpen={props.gallery.setOpen}
          refreshLink={props.refreshLink}
          downloadLink={props.gallery.link(props.attachment.id)}
          sender={props.sender}
          caption={props.caption}
          actions={props.actions}
          onDownload={(e) => {
            // As in a message's gallery: saved under its own name from a link that works now, not opened in a new tab.
            e.preventDefault();
            void props.gallery.save(props.attachment);
          }}
        />
      </div>
    </Show>
  );
}

interface QuestionVideoProps {
  attachment: Attachment;
  group: string;
  gallery: QuestionGallery;
  refreshLink?: RefreshLink;
  sender?: ViewerSender;
  caption?: string;
  /** Controls beside the caption in the viewer: Select or Submit for the option this is the media of. */
  actions?: ViewerActions;
}

/**
 * A question's video (the question's own, or an option's): a player that plays where it is and, with Voidable 0.42's
 * `<void-player lightbox-group>`, opens large in the question's gallery with its pictures and other videos. The video
 * element itself moves into the lightbox and back, so it goes on playing from the same place.
 */
export function QuestionVideo(props: QuestionVideoProps) {
  return (
    <Show when={!props.attachment.removal} fallback={<RemovedAttachment attachment={props.attachment} />}>
      <QuestionPlayer {...props} />
    </Show>
  );
}

function QuestionPlayer(props: QuestionVideoProps) {
  let player!: LightboxHost;
  let video!: HTMLVideoElement;
  const nativeFullscreen = prefersNativeVideoFullscreen();
  const controlsList = videoControlsList(nativeFullscreen);
  // Fixed for the player's life: with an older Scope's Voidable the player has no lightbox.
  const lightbox = hasPlayerLightbox();
  const state = createInlineLink(() => props.attachment, props.refreshLink, () => video.load());
  const [open, setOpen] = createSignal(false);
  let box!: HTMLDivElement;
  const pool = createPooledVideo(() => video, () => box, () => state.link().url);
  onSettled(() => trackPlayer(video));
  // On a desktop, fullscreen from the player (a double click, a WebKit without controlsList) opens the gallery
  // instead: in Scope it would take the whole window, and WebKitGTK froze the video there.
  onSettled(() => {
    if (nativeFullscreen) return;
    return redirectVideoFullscreen(video, () => {
      if (lightbox) player.open = true;
    });
  });
  const ratio = () => {
    const { width, height } = props.attachment;
    return width && height ? width / height : undefined;
  };
  // Inside a hidden element an open lightbox would be invisible and still hold the page.
  const showFailed = () => state.failed() && !open();
  const label = () => props.caption || props.attachment.filename;
  return (
    <div
      ref={box}
      class="sf-question__video"
      data-orientation={(ratio() ?? 16 / 9) < 1 ? 'portrait' : 'landscape'}
      style={{ '--sf-media-ratio': ratio() }}
    >
      <void-player
        ref={[
          (el: HTMLElement) => {
            player = el as LightboxHost;
          },
          voidEvents('void-player', {
            'void-expire': (e) => {
              if (pool.released()) return;
              if (e.detail.reason === 'error') state.loadFailed();
              else state.expiring();
            },
            // Shown large, this very element moves into the lightbox: it keeps its slot there.
            'void-show': () => pool.slot()?.setPinned(true),
            'void-hide': () => pool.slot()?.setPinned(false),
            'void-open': () => {
              setOpen(true);
              props.gallery.setOpen(true);
            },
            'void-close': () => {
              setOpen(false);
              props.gallery.setOpen(false);
            },
            'void-download': (e) => {
              // As in a message's gallery: saved under its own name from a link that works now, not opened in a new tab.
              e.preventDefault();
              void props.gallery.save(props.attachment);
            },
          }),
        ]}
        class={ratio() ? undefined : 'sf-media--unsized'}
        style={{ display: showFailed() ? 'none' : undefined }}
        lightbox-group={lightbox ? props.group : undefined}
        label={label()}
        data-attachment={props.attachment.id}
        download-src={props.gallery.link(props.attachment.id)?.url ?? ''}
        expires={state.link().urlExpiresAt ?? ''}
      >
        <video
          ref={(el) => {
            video = el;
          }}
          controls
          controlslist={controlsList}
          playsinline
          preload="metadata"
          aria-label={label()}
          width={props.attachment.width}
          height={props.attachment.height}
          onLoadedMetadata={() => state.loaded()}
          onError={() => !pool.released() && state.loadFailed()}
        />
        <pool.Resume label={label()} />
        <Show when={props.sender}>
          {(sender) => <ViewerHeader sender={sender()} file={props.attachment.filename} part="player" />}
        </Show>
        <Show when={props.caption || props.actions}>
          <void-player-caption class="sf-viewer-caption">
            <ViewerCaption caption={props.caption} actions={props.actions} />
          </void-player-caption>
        </Show>
      </void-player>
      <Show when={showFailed()}>
        <MediaFailed kind="video" attachment={props.attachment} refreshLink={props.refreshLink} onRetry={() => void state.retry()} />
      </Show>
    </div>
  );
}

/** Where a video starts in the gallery: where the inline player was, and whether it was playing. */
interface PlaybackStart {
  time: number;
  playing: boolean;
}

/** The large player of a video in the message's gallery. It exists only while its slide is on show. */
function GalleryVideo(props: {
  attachment: Attachment;
  link: Link;
  controlsList: string;
  nativeFullscreen: boolean;
  start: PlaybackStart | null;
  onMedia: (video: HTMLVideoElement | undefined) => void;
  onExpire: (e: CustomEvent<{ reason: string }>) => void;
  onError: () => void;
}) {
  let video!: HTMLVideoElement;
  let started = false;
  /** The gallery's player is going: what its element reports while it closes its pipeline is no failure. */
  let closing = false;
  // Once it can seek: on to where the inline player was, and playing if that was.
  const begin = () => {
    if (started) return;
    started = true;
    const start = props.start;
    if (!start) return;
    if (start.time > 0) video.currentTime = start.time;
    if (start.playing) void Promise.resolve(video.play()).catch(() => {});
  };
  onSettled(() => {
    props.onMedia(video);
    const untrackPlayer = trackPlayer(video);
    // On a desktop the gallery is the large view: fullscreen from here would take the whole window.
    const unredirect = props.nativeFullscreen ? undefined : redirectVideoFullscreen(video);
    if (video.readyState >= 1) begin();
    return () => {
      untrackPlayer();
      unredirect?.();
      props.onMedia(undefined);
      // Closes the large player's pipeline now, before the inline player takes its src back (slot.giveBack): WebKitGTK
      // would otherwise keep this GStreamer pipeline open until the element is collected, and the clip held two.
      closing = true;
      if (!video.paused) video.pause();
      video.removeAttribute('src');
      try {
        video.load();
      } catch {
        // jsdom.
      }
    };
  });
  return (
    <void-player
      ref={voidEvents('void-player', { 'void-expire': (e) => !closing && props.onExpire(e) })}
      expires={props.link.urlExpiresAt ?? ''}
    >
      <video
        ref={(el) => {
          video = el;
        }}
        controls
        controlslist={props.controlsList}
        playsinline
        preload="metadata"
        aria-label={props.attachment.filename}
        width={props.attachment.width}
        height={props.attachment.height}
        onLoadedMetadata={begin}
        onError={() => !closing && props.onError()}
        src={props.link.url}
      />
    </void-player>
  );
}

export interface PlayerProps extends FileProps {
  kind: 'video' | 'audio';
  /** The message's gallery: a video is an item of it where the page's Voidable can show it there. */
  gallery?: MessageGallery;
  sender?: ViewerSender;
  caption?: string;
}

export function PlayerAttachment(props: PlayerProps) {
  let player!: HTMLElement;
  let media!: HTMLMediaElement;
  let lightbox: LightboxHost | undefined;
  // Fixed for the player's life: whether the device keeps the player's own fullscreen, and whether it is in the gallery.
  const nativeFullscreen = prefersNativeVideoFullscreen();
  const controlsList = props.kind === 'video' ? videoControlsList(nativeFullscreen) : 'nodownload';
  const gallery = props.kind === 'video' && untrack(() => !!props.gallery) && hasLightbox();
  const [near, setNear] = createSignal(typeof IntersectionObserver === 'undefined');
  // Not "metadata" while a clip is far away: WebKitGTK keeps the wrong length, even after a change to "auto".
  const preload = () => (!needsFullPreload(props.attachment) ? 'metadata' : near() ? 'auto' : 'none');
  onSettled(() => {
    if (near() || !needsFullPreload(props.attachment)) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        observer.disconnect();
        setNear(true);
      },
      { root: player.closest('.sf-messages'), rootMargin: '100% 0px' },
    );
    observer.observe(player);
    return () => observer.disconnect();
  });
  onSettled(() => trackPlayer(media));
  // On a desktop, fullscreen from the inline player (a double click, a WebKit without controlsList) opens the
  // gallery instead: in Scope it would take the whole window, and WebKitGTK froze the video there.
  onSettled(() => {
    if (props.kind !== 'video' || nativeFullscreen) return;
    return redirectVideoFullscreen(media as HTMLVideoElement, () => {
      if (gallery && lightbox) lightbox.open = true;
    });
  });
  const state = createInlineLink(() => props.attachment, props.refreshLink, () => media.load());
  // A video's src comes from the pool of live pipelines; an audio player's is its own.
  const pool =
    props.kind === 'video'
      ? createPooledVideo(() => media as HTMLVideoElement, () => player, () => state.link().url)
      : undefined;
  const released = () => !!pool?.released();
  const ratio = () => {
    const { width, height } = props.attachment;
    return width && height ? width / height : undefined;
  };
  const [error, setError] = createSignal('');
  let box!: HTMLDivElement;
  let disposed = false;
  onCleanup(() => {
    disposed = true;
  });
  // The player's own menu doesn't offer it (controlsList), as its link opens the file rather than saving it.
  async function download(): Promise<void> {
    const link = (await props.refreshLink?.(props.attachment.id, 'attachment')) ?? null;
    if (disposed) return;
    if (!link?.url) {
      setError("Couldn't get this file. Try again.");
      return;
    }
    setError('');
    saveFile(link.url, props.attachment.filename, box);
  }
  const mediaClass = () => {
    const r = ratio();
    if (props.kind === 'audio') return 'sf-media';
    if (!r) return 'sf-media sf-media--unsized';
    return r < 1 ? 'sf-media sf-media--portrait' : 'sf-media';
  };

  /** In the gallery: whether this video's slide is on show, and with it its large player. */
  const [shown, setShown] = createSignal(false);
  let start: PlaybackStart | null = null;
  let big: HTMLVideoElement | undefined;
  /**
   * The gallery shows the video: it carries on there from where the inline player was. The inline player lends its
   * slot to the large one and lets go of its src, so the clip has one pipeline.
   */
  function showLarge(): void {
    if (shown()) return;
    const saved = pool?.slot()?.saved();
    const time = media.hasAttribute('src') ? media.currentTime : (saved?.time ?? media.currentTime);
    start = { time: time || 0, playing: !media.paused && !media.ended };
    if (start.playing) media.pause();
    pool?.slot()?.lend();
    setShown(true);
  }
  /** The gallery browsed away or closed: the large player goes, and the inline one comes back where it was. */
  function hideLarge(): void {
    if (!shown()) return;
    let time: number | undefined;
    if (big) {
      time = big.currentTime;
      big.pause();
    }
    start = null;
    setShown(false);
    const slot = pool?.slot();
    if (slot) {
      // Once the large player has gone, so the two never hold a pipeline at once.
      flush();
      slot.giveBack(time);
    } else if (time !== undefined && Number.isFinite(time)) media.currentTime = time;
  }

  const shareInViewer = () => <ShareButton attachment={props.attachment} shares={props.shares} />;
  const expand = () => (
    <void-lightbox
      ref={[
        (el: HTMLElement) => {
          lightbox = el as LightboxHost;
        },
        voidEvents('void-lightbox', {
          'void-open': () => props.gallery!.onOpen(true),
          'void-close': () => {
            hideLarge();
            props.gallery!.onOpen(false);
          },
          'void-show': () => showLarge(),
          'void-hide': () => hideLarge(),
          'void-download': (e) => props.gallery!.onDownload(e),
        }),
      ]}
      lightbox-group={props.gallery!.group}
      label={props.attachment.filename}
      data-attachment={props.attachment.id}
      download-src={props.gallery!.downloadLink?.url ?? ''}
    >
      <void-lightbox-trigger>
        <void-button size="sm" variant="outline" aria-label={`Expand ${props.attachment.filename}`}>
          Expand
        </void-button>
      </void-lightbox-trigger>
      <DocumentHeader sender={props.sender} file={props.attachment.filename} part="lightbox" action={shareInViewer} />
      <void-lightbox-content class="sf-video-lightbox">
        <Show when={shown()}>
          <GalleryVideo
            attachment={props.attachment}
            link={state.link()}
            controlsList={controlsList}
            nativeFullscreen={nativeFullscreen}
            start={start}
            onMedia={(v) => {
              big = v;
            }}
            onExpire={(e) => (e.detail.reason === 'error' ? state.loadFailed() : state.expiring())}
            onError={() => state.loadFailed()}
          />
        </Show>
      </void-lightbox-content>
      <Show when={props.caption}>
        {(caption) => (
          <void-lightbox-caption class="sf-viewer-caption">
            <CaptionText text={caption()} />
          </void-lightbox-caption>
        )}
      </Show>
    </void-lightbox>
  );

  return (
    <div
      ref={box}
      class="sf-media-player"
      data-kind={props.kind}
      data-failed={state.failed() ? '' : undefined}
      style={{ '--sf-media-ratio': ratio() }}
    >
      <void-player
        ref={[
          (el: HTMLElement) => {
            player = el;
          },
          voidEvents('void-player', {
            'void-expire': (e) => {
              if (released()) return;
              if (e.detail.reason === 'error') state.loadFailed();
              else state.expiring();
            },
          }),
        ]}
        class={mediaClass()}
        style={{ display: state.failed() ? 'none' : undefined }}
        expires={state.link().urlExpiresAt ?? ''}
      >
        <Show
          when={props.kind === 'video'}
          fallback={
            <audio
              ref={(el) => {
                media = el;
              }}
              controls
              controlslist={controlsList}
              preload={preload()}
              aria-label={props.attachment.filename}
              onLoadedMetadata={() => state.loaded()}
              onError={() => state.loadFailed()}
              src={state.link().url}
            />
          }
        >
          <video
            ref={(el) => {
              media = el;
            }}
            controls
            controlslist={controlsList}
            playsinline
            preload="metadata"
            aria-label={props.attachment.filename}
            width={props.attachment.width}
            height={props.attachment.height}
            onLoadedMetadata={() => state.loaded()}
            onError={() => !released() && state.loadFailed()}
          />
          {pool ? <pool.Resume label={props.attachment.filename} /> : null}
        </Show>
      </void-player>
      {/* Once the clip has failed, the failure card offers the file instead. */}
      <Show
        when={state.failed()}
        fallback={
          <div class="sf-media-player__meta">
            <span class="sf-media-player__name">{props.attachment.filename}</span>
            {/* Together, as a document's View and Download: in a narrow portrait player they wrap as one. */}
            <span class="sf-media-player__actions">
              {gallery ? expand() : null}
              <void-button
                size="sm"
                variant="outline"
                aria-label={`Download ${props.attachment.filename}`}
                ref={voidEvents('void-button', { 'void-click': () => void download() })}
              >
                Download
              </void-button>
              <FileOptionsMenu attachment={props.attachment} shares={props.shares} />
            </span>
            <Show when={error()}>
              <span class="sf-media-player__error" role="status">
                {error()}
              </span>
            </Show>
          </div>
        }
      >
        <MediaFailed
          kind={props.kind}
          attachment={props.attachment}
          refreshLink={props.refreshLink}
          onRetry={() => void state.retry()}
        />
      </Show>
    </div>
  );
}

/** How long before it expires a download link is replaced while the viewer is open. */
const DOWNLOAD_RENEW_MS = 60_000;
/** The least time between two requests for the same file's download link that nobody pressed for. */
const DOWNLOAD_RETRY_MS = 10_000;

/**
 * Links with the attachment disposition for the viewer's Download, for the pictures and documents of one message. They are
 * fetched when its viewer opens, and replaced before they expire for as long as it stays open.
 */
function createDownloadLinks(ids: Accessor<string[]>, open: Accessor<boolean>, refreshLink: RefreshLink | undefined) {
  const [links, setLinks] = createSignal<Record<string, Link>>({});
  /** The links as of the last write: links() lags a write until Solid flushes, and fresh() may follow a fetch at once. */
  const latest = new Map<string, Link>();
  const timers = new Map<string, ReturnType<typeof setTimeout>>();
  const asked = new Map<string, number>();
  let disposed = false;
  const stop = () => {
    for (const timer of timers.values()) clearTimeout(timer);
    timers.clear();
  };
  onCleanup(() => {
    disposed = true;
    stop();
  });

  function schedule(id: string, link: Link | undefined): void {
    clearTimeout(timers.get(id));
    const now = Date.now();
    const expires = link?.urlExpiresAt ? Date.parse(link.urlExpiresAt) : NaN;
    if (link?.url && Number.isNaN(expires)) return;
    const due = Math.max(link?.url ? expires - DOWNLOAD_RENEW_MS : now, (asked.get(id) ?? -Infinity) + DOWNLOAD_RETRY_MS);
    timers.set(id, setTimeout(() => void fetch(id), Math.max(0, due - now)));
  }

  async function fetch(id: string): Promise<Link | null> {
    asked.set(id, Date.now());
    const next = (await refreshLink?.(id, 'attachment')) ?? null;
    if (disposed) return null;
    if (next) {
      latest.set(id, next);
      setLinks((prev) => ({ ...prev, [id]: next }));
    }
    if (open()) schedule(id, latest.get(id));
    return next;
  }

  createEffect(
    () => [open(), ids()] as const,
    ([isOpen, list]) => {
      if (!isOpen) {
        stop();
        return;
      }
      for (const id of list) if (!timers.has(id)) schedule(id, latest.get(id));
    },
  );

  return {
    link: (id: string): Link | undefined => links()[id],
    /** A link that works now, fetched if need be; null if there is none to be had. */
    async fresh(id: string): Promise<Link | null> {
      const current = latest.get(id);
      if (current && !isLinkExpired(current)) return current;
      const next = await fetch(id);
      return next && !isLinkExpired(next) ? next : null;
    },
  };
}

interface MessageAttachmentsProps {
  attachments: Attachment[];
  group: string;
  refreshLink?: RefreshLink;
  shares?: AttachmentShares;
  /** Shown above an image in the large view. */
  sender?: ViewerSender;
  /** The message text, shown below an image in the large view. */
  caption?: string;
  /** How a Markdown file in the document viewer shows mentions and channels, as the message text does. */
  renderText?: RenderText;
  renderCode?: RenderCode;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
}

/** The files of one message, in order. Its images open as one gallery. */
export function MessageAttachments(props: MessageAttachmentsProps) {
  let files!: HTMLDivElement;
  const [galleryOpen, setGalleryOpen] = createSignal(false);
  // Keyed by ID: a fresh link gives a new object, and a new element would stop playback and close the lightbox.
  const byId = createMemo(() => new Map(props.attachments.map((a) => [a.id, a])));
  // What the gallery shows: the pictures, and the documents and videos too where the page's Voidable can show them in it.
  const documentsInGallery = hasLightbox();
  const inGallery = (a: Attachment): boolean => {
    const kind = attachmentKind(a);
    if (kind === 'image') return true;
    if (!documentsInGallery) return false;
    return kind === 'video' || (kind === 'file' && (!!viewableKind(a) || !!shownModel(a)));
  };
  const galleryIds = createMemo(() => props.attachments.filter((a) => a.url && !a.removal && inGallery(a)).map((a) => a.id));
  /** The gallery as a document or a video of the message gets it. */
  const galleryFor = (id: string): MessageGallery => ({
    group: props.group,
    get open() {
      return galleryOpen();
    },
    onOpen: setGalleryOpen,
    get downloadLink() {
      return downloads.link(id);
    },
    onDownload: (e) => onDownload(e, id),
  });
  const downloads = createDownloadLinks(galleryIds, galleryOpen, props.refreshLink);
  const caption = () => props.caption?.trim() || undefined;

  /** Finds out which of the files have a public link or may get one, once a reader turns to them. */
  const lookAtShares = () => props.shares?.look(props.attachments.filter((a) => !a.removal).map((a) => a.id));
  // Without a pointer that hovers, or in the viewer, there is no such moment before the action is wanted.
  onSettled(() => {
    if (typeof matchMedia === 'function' && matchMedia('(hover: none)').matches) lookAtShares();
  });
  createEffect(galleryOpen, (isOpen) => {
    if (isOpen) lookAtShares();
  });

  /**
   * Download in the lightbox: the browser's is cancelled, and the file is saved under its own name from a link that
   * works now, fetched if the one shown hasn't come yet or has expired. Without that it would open the file in a new
   * tab, navigate to a dead link, or (through Scope's proxy) save it under the stored file's name. An older Voidable
   * has no void-download; its Download stays as it is.
   */
  function onDownload(e: CustomEvent<{ href: unknown }>, id: string): void {
    e.preventDefault();
    void saveWithFreshLink(id);
  }
  async function saveWithFreshLink(id: string): Promise<void> {
    const link = await downloads.fresh(id);
    const attachment = byId().get(id);
    if (!link?.url || !attachment) return;
    // In the open lightbox, the one part of the page that isn't inert.
    saveFile(link.url, attachment.filename, files.querySelector('dialog[open]') ?? files);
  }

  return (
    <div class="sf-msg__files-box">
      <div
        ref={files}
        class={props.attachments.length > 1 ? 'sf-msg__files sf-msg__files--several' : 'sf-msg__files'}
        onPointerOver={lookAtShares}
        onFocusIn={lookAtShares}
      >
        <For each={[...byId().keys()]}>
          {(id) => {
            // The first run always finds it: the ID comes from byId.
            const attachment = createMemo<Attachment>((prev) => byId().get(id) ?? (prev as Attachment));
            // Without a link (media turned off since) there is nothing to show but the file's name.
            const kind = createMemo(() => (attachment().url ? attachmentKind(attachment()) : 'file'));
            return (
              <Switch
                fallback={
                  <FileDownload attachment={attachment()} refreshLink={props.refreshLink} shares={props.shares} />
                }
              >
                <Match when={attachment().removal}>
                  <RemovedAttachment attachment={attachment()} />
                </Match>
                <Match when={kind() === 'file' && viewableKind(attachment())}>
                  {(doc) => (
                    <DocumentFile
                      attachment={attachment()}
                      kind={doc()}
                      refreshLink={props.refreshLink}
                      shares={props.shares}
                      sender={props.sender}
                      renderText={props.renderText}
                      renderCode={props.renderCode}
                      onNavigateDeepLink={props.onNavigateDeepLink}
                      gallery={galleryFor(id)}
                    />
                  )}
                </Match>
                <Match when={kind() === 'file' && shownModel(attachment())}>
                  {(format) => (
                    <ModelFile
                      attachment={attachment()}
                      format={format()}
                      refreshLink={props.refreshLink}
                      shares={props.shares}
                      gallery={galleryFor(id)}
                      sender={props.sender}
                      caption={caption()}
                    />
                  )}
                </Match>
                <Match when={kind() === 'image'}>
                  <ImageAttachment
                    attachment={attachment()}
                    refreshLink={props.refreshLink}
                    shares={props.shares}
                    group={props.group}
                    galleryOpen={galleryOpen()}
                    onGalleryOpen={setGalleryOpen}
                    downloadLink={downloads.link(id)}
                    sender={props.sender}
                    caption={caption()}
                    onDownload={(e) => onDownload(e, id)}
                  />
                </Match>
                <Match when={kind() === 'video'}>
                  <PlayerAttachment
                    kind="video"
                    attachment={attachment()}
                    refreshLink={props.refreshLink}
                    shares={props.shares}
                    gallery={galleryFor(id)}
                    sender={props.sender}
                    caption={caption()}
                  />
                </Match>
                <Match when={kind() === 'audio'}>
                  <PlayerAttachment kind="audio" attachment={attachment()} refreshLink={props.refreshLink} shares={props.shares} />
                </Match>
              </Switch>
            );
          }}
        </For>
      </div>
    </div>
  );
}
