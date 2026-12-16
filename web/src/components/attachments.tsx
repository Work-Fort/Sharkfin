// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createMemo, createSignal, on, onCleanup, onMount, untrack, type Accessor } from 'solid-js';
import type { Attachment, AttachmentDisposition, AttachmentUrl } from '@workfort/sharkfin-client';
import { attachmentKind, isLinkExpired, needsFullPreload } from '../lib/attachments';
import { trackPlayer } from '../lib/media-remote';

/** Gets a fresh signed link, or null if there is none to be had. Never rejects. */
export type RefreshLink = (id: string, disposition: AttachmentDisposition) => Promise<AttachmentUrl | null>;

type Link = Pick<Attachment, 'url' | 'urlExpiresAt'>;

/** Fresh links tried in a row for a file that doesn't load, before saying so. */
const MAX_REFRESHES = 3;

interface FileProps {
  attachment: Attachment;
  refreshLink?: RefreshLink;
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

  createEffect(
    on(
      () => attachment().url,
      (url) => {
        if (url && isLinkExpired(link())) setLink(pick());
      },
      { defer: true },
    ),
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

/** A file with its name, size and download link. */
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

  onMount(() => {
    if (props.attachment.inline) void refresh();
  });

  let following = false;
  async function download(): Promise<void> {
    if (!(await refresh())) {
      if (!disposed) setError("Couldn't get this file. Try again.");
      return;
    }
    setError('');
    await chip.updateComplete;
    following = true;
    chip.querySelector<HTMLAnchorElement>('a[href]')?.click();
    following = false;
  }

  return (
    <void-file-chip
      ref={(el: HTMLElement) => {
        chip = el;
      }}
      name={props.attachment.filename}
      bytes={props.attachment.sizeBytes}
      type={props.attachment.contentType}
      href={link().url ?? ''}
      expires={link().urlExpiresAt ?? ''}
      error={error()}
      on:void-expire={() => void refresh()}
      on:void-retry={() => void download()}
      on:click={(e: MouseEvent) => {
        // A link can be stale here when the timer behind void-expire slept with the computer.
        if (following || !(e.target as Element).closest('a[href]') || !isLinkExpired(link())) return;
        e.preventDefault();
        void download();
      }}
    />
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
        <void-button size="sm" variant="ghost" on:void-click={() => props.onRetry()}>
          Try again
        </void-button>
      </div>
    </div>
  );
}

interface ImageProps extends FileProps {
  group: string;
  galleryOpen: boolean;
  onGalleryOpen: (open: boolean) => void;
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
        expires={expires()}
        on:void-expire={(e: CustomEvent<{ reason: string }>) =>
          e.detail.reason === 'error' ? state.loadFailed() : state.expiring()
        }
        on:void-open={() => props.onGalleryOpen(true)}
        on:void-close={() => props.onGalleryOpen(false)}
      >
        <img
          ref={img}
          alt={props.attachment.filename}
          width={size()?.width}
          height={size()?.height}
          loading="lazy"
          on:load={() => {
            setLoaded(true);
            setNatural({ width: img.naturalWidth, height: img.naturalHeight });
            state.loaded();
          }}
          on:error={() => {
            setLoaded(false);
            state.loadFailed();
          }}
          src={state.link().url}
        />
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

function PlayerAttachment(props: FileProps & { kind: 'video' | 'audio' }) {
  let player!: HTMLElement;
  let media!: HTMLMediaElement;
  const [near, setNear] = createSignal(typeof IntersectionObserver === 'undefined');
  // Not "metadata" while a clip is far away: WebKitGTK keeps the wrong length, even after a change to "auto".
  const preload = () => (!needsFullPreload(props.attachment) ? 'metadata' : near() ? 'auto' : 'none');
  onMount(() => {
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
    onCleanup(() => observer.disconnect());
  });
  onMount(() => onCleanup(trackPlayer(media)));
  const state = createInlineLink(() => props.attachment, props.refreshLink, () => media.load());
  const ratio = () => {
    const { width, height } = props.attachment;
    return width && height ? width / height : undefined;
  };
  const mediaClass = () => {
    const r = ratio();
    if (props.kind === 'audio') return 'sf-media';
    if (!r) return 'sf-media sf-media--unsized';
    return r < 1 ? 'sf-media sf-media--portrait' : 'sf-media';
  };

  return (
    <>
      <void-player
        ref={(el: HTMLElement) => {
          player = el;
        }}
        class={mediaClass()}
        style={{ display: state.failed() ? 'none' : undefined, '--sf-media-ratio': ratio() }}
        expires={state.link().urlExpiresAt ?? ''}
        on:void-expire={(e: CustomEvent<{ reason: string }>) =>
          e.detail.reason === 'error' ? state.loadFailed() : state.expiring()
        }
      >
        <Show
          when={props.kind === 'video'}
          fallback={
            <audio
              ref={(el) => {
                media = el;
              }}
              controls
              preload={preload()}
              aria-label={props.attachment.filename}
              on:loadedmetadata={() => state.loaded()}
              on:error={() => state.loadFailed()}
              src={state.link().url}
            />
          }
        >
          <video
            ref={(el) => {
              media = el;
            }}
            controls
            playsinline
            preload="metadata"
            aria-label={props.attachment.filename}
            width={props.attachment.width}
            height={props.attachment.height}
            on:loadedmetadata={() => state.loaded()}
            on:error={() => state.loadFailed()}
            src={state.link().url}
          />
        </Show>
      </void-player>
      <Show when={state.failed()}>
        <MediaFailed
          kind={props.kind}
          attachment={props.attachment}
          refreshLink={props.refreshLink}
          onRetry={() => void state.retry()}
        />
      </Show>
    </>
  );
}

/** The files of one message, in order. Its images open as one gallery. */
export function MessageAttachments(props: { attachments: Attachment[]; group: string; refreshLink?: RefreshLink }) {
  const [galleryOpen, setGalleryOpen] = createSignal(false);
  // Keyed by ID: a fresh link gives a new object, and a new element would stop playback and close the lightbox.
  const byId = createMemo(() => new Map(props.attachments.map((a) => [a.id, a])));

  return (
    <div class="sf-msg__files-box">
      <div class={props.attachments.length > 1 ? 'sf-msg__files sf-msg__files--several' : 'sf-msg__files'}>
        <For each={[...byId().keys()]}>
          {(id) => {
            const attachment = createMemo<Attachment>((prev) => byId().get(id) ?? prev, byId().get(id)!);
            // Without a link (media turned off since) there is nothing to show but the file's name.
            const kind = createMemo(() => (attachment().url ? attachmentKind(attachment()) : 'file'));
            return (
              <Switch fallback={<FileDownload attachment={attachment()} refreshLink={props.refreshLink} />}>
                <Match when={kind() === 'image'}>
                  <ImageAttachment
                    attachment={attachment()}
                    refreshLink={props.refreshLink}
                    group={props.group}
                    galleryOpen={galleryOpen()}
                    onGalleryOpen={setGalleryOpen}
                  />
                </Match>
                <Match when={kind() === 'video'}>
                  <PlayerAttachment kind="video" attachment={attachment()} refreshLink={props.refreshLink} />
                </Match>
                <Match when={kind() === 'audio'}>
                  <div class="sf-media-audio">
                    <span class="sf-media-audio__name">{attachment().filename}</span>
                    <PlayerAttachment kind="audio" attachment={attachment()} refreshLink={props.refreshLink} />
                  </div>
                </Match>
              </Switch>
            );
          }}
        </For>
      </div>
    </div>
  );
}
