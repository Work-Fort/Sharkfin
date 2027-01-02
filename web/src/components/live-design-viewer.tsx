// SPDX-License-Identifier: Apache-2.0
// What a live design shows. Each new revision takes the place of the last one only when it is ready; one that can't be
// shown leaves the last one on screen and is reported to the owner, not to the reader.
import { Match, Show, Switch, createEffect, createSignal, onCleanup } from 'solid-js';
import type { LiveDesignSession } from '@workfort/sharkfin-client';
import type { VoidModelViewer, VoidModelViewerLoadDetail } from '@voidable/model-viewer';
import { htmlPreviewUrl } from '../lib/documents';
import { designIcon, designView, fileFromHeaders, fitAbove, hintDone, saveHintDone, type DesignFile, type ViewCamera } from '../lib/live-design';
import { loadModelViewer } from '../lib/model-poster';
import { domEvent } from '../lib/void-events';
import type { LiveDesignStore } from '../stores/live-designs';
import type { RefreshLink } from './attachments';
import { LiveDesignIcon } from './live-design-card';
import { LiveDesignPreview } from './live-design-preview';

/** A revision that can't be shown, with the code its owner gets. */
class DesignError extends Error {
  constructor(readonly code: string, message: string) {
    super(message);
  }
}

type Model = { format: string; data: ArrayBuffer };
type Shown = 'model' | 'image' | 'page';

const coarsePointer = () => typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches;

/** What stays free for the hint under a part, in pixels. */
const HINT_ROOM = 48;

export interface LiveDesignViewerProps {
  design: LiveDesignSession;
  designs: LiveDesignStore;
  refreshLink?: RefreshLink;
  /** Says whether a running page has gone although nothing said that the design ended. */
  onGone: (gone: boolean) => void;
}

/** One design. Create a new one for another design, so that each starts with a camera of its own. */
export function LiveDesignViewer(props: LiveDesignViewerProps) {
  const [shown, setShown] = createSignal<Shown | null>(null);
  /** The model in the 3D view. The view stays as long as this one does: it keeps the reader's camera. */
  const [model, setModel] = createSignal<Model | null>(null);
  const [image, setImage] = createSignal<string | null>(null);
  const [page, setPage] = createSignal<string | null>(null);
  /** The last picture of an ended page can't be shown. */
  const [noSnapshot, setNoSnapshot] = createSignal(false);
  const [hint, setHint] = createSignal(!hintDone());
  let viewer: VoidModelViewer | undefined;
  /** Settles the load of the model that the 3D view was given last. */
  let settle: ((error: DesignError | null) => void) | undefined;
  let disposed = false;
  const abort = new AbortController();

  const urls = new Set<string>();
  const newUrl = (blob: Blob) => {
    const url = URL.createObjectURL(blob);
    urls.add(url);
    return url;
  };
  const dropUrl = (url: string | null) => {
    if (url && urls.delete(url)) URL.revokeObjectURL(url);
  };
  onCleanup(() => {
    disposed = true;
    abort.abort();
    settle?.(null);
    for (const url of urls) URL.revokeObjectURL(url);
    urls.clear();
  });

  // ---- One revision at a time ------------------------------------------------

  type Wanted = { attachmentId: string; revision: number; snapshot: boolean };
  let wanted: Wanted | null = null;
  let busy = false;
  /** The file shown or tried last. */
  let done = '';

  /** Shows the newest revision asked for, after the one being loaded; those in between are skipped. */
  function want(next: Wanted): void {
    wanted = next;
    if (!busy) void run();
  }

  async function run(): Promise<void> {
    busy = true;
    while (wanted && !disposed) {
      const next = wanted;
      wanted = null;
      if (next.attachmentId === done) continue;
      done = next.attachmentId;
      try {
        await showFile(next.attachmentId);
      } catch (e) {
        if (disposed) break;
        const error = e instanceof DesignError ? e : new DesignError('RENDER_FAILED', 'The file could not be shown.');
        // Not the file's fault, maybe: tried again after a reconnect.
        if (error.code === 'FETCH_FAILED' && done === next.attachmentId) done = '';
        if (next.snapshot) setNoSnapshot(true);
        else props.designs.reportError(props.design.id, { revision: next.revision, code: error.code, message: error.message });
      }
    }
    busy = false;
  }

  createEffect(
    (): Wanted | null => {
      const d = props.design;
      // Read so that a reconnect asks again for a file that could not be fetched.
      if (!props.designs.connected()) return null;
      if (d.kind === 'artifact') return d.attachmentId ? { attachmentId: d.attachmentId, revision: d.revision, snapshot: false } : null;
      return d.status === 'ended' && d.endedSnapshotAttachmentId
        ? { attachmentId: d.endedSnapshotAttachmentId, revision: d.revision, snapshot: true }
        : null;
    },
    (next) => {
      if (next) want(next);
    },
  );

  async function fetchFile(id: string): Promise<{ file: DesignFile; blob: Blob; url: string }> {
    for (let attempt = 0; attempt < 2; attempt++) {
      const url = (await props.refreshLink?.(id, 'attachment', { proxy: true }))?.url;
      if (!url || disposed) break;
      try {
        // Scope serves the link from its own origin and needs its session cookie; another origin gets none.
        const res = await fetch(url, { credentials: 'same-origin', signal: abort.signal });
        if (res.ok) return { file: fileFromHeaders(res.headers), blob: await res.blob(), url };
      } catch {
        // Once more.
      }
    }
    throw new DesignError('FETCH_FAILED', 'The file could not be fetched.');
  }

  async function showFile(id: string): Promise<void> {
    const { file, blob, url } = await fetchFile(id);
    if (disposed) return;
    props.designs.rememberFile(id, file);
    const view = designView(file);
    if (!view) throw new DesignError('UNSUPPORTED_FORMAT', 'The viewer cannot show files of this type.');
    if (view.as === 'model') await showModel({ format: view.format, data: await blob.arrayBuffer() });
    else if (view.as === 'image') await showImage(blob, file);
    else {
      const page = htmlPreviewUrl(url, false);
      // A link to the object store only downloads: no page is served there.
      if (page === url) throw new DesignError('UNSUPPORTED_FORMAT', 'The viewer cannot show files of this type.');
      setPage(page);
      setShown('page');
    }
    if (disposed) return;
    // The last revision was a file of another kind.
    if (view.as !== 'model') setModel(null);
    if (view.as !== 'image') {
      dropUrl(image());
      setImage(null);
    }
    if (view.as !== 'page') setPage(null);
  }

  async function showImage(blob: Blob, file: DesignFile): Promise<void> {
    const type = /\.svg$/i.test(file.filename) ? 'image/svg+xml' : file.contentType;
    const url = newUrl(new Blob([blob], { type }));
    const probe = new Image();
    probe.src = url;
    try {
      await probe.decode();
    } catch {
      dropUrl(url);
      throw new DesignError('DECODE_FAILED', 'The image could not be decoded.');
    }
    if (disposed) return;
    const last = image();
    setImage(url);
    setShown('image');
    dropUrl(last);
  }

  function load(next: Model): Promise<DesignError | null> {
    return new Promise((resolve) => {
      settle = resolve;
      setModel(next);
    });
  }

  async function showModel(next: Model): Promise<void> {
    try {
      await loadModelViewer();
    } catch {
      throw new DesignError('FETCH_FAILED', 'The 3D view could not be loaded.');
    }
    if (disposed) return;
    // A picture or page on show stays over the 3D view until the model is drawn.
    const before = shown();
    if (!before) setShown('model');
    const error = await load(next);
    if (disposed) return;
    if (!error) setShown('model');
    else {
      // A 3D view that has a part keeps it.
      if (before !== 'model') {
        setModel(null);
        setShown(before);
      }
      throw error;
    }
  }

  function settled(data: VoidModelViewerLoadDetail['model'], error: DesignError | null): void {
    // The last good part is loaded again when the browser gives a lost context back: that says nothing about the new one.
    if (data !== model()?.data) return;
    settle?.(error);
    settle = undefined;
  }

  // While the hint is on show, the part is fitted above it, until the reader moves the view.
  let fitted: { center: ViewCamera['target']; radius: number; top: number } | undefined;
  let sizes: ResizeObserver | undefined;
  onCleanup(() => sizes?.disconnect());

  function adopt(el: VoidModelViewer): void {
    viewer = el;
    fitted = undefined;
    sizes?.disconnect();
    sizes = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(fit);
    sizes?.observe(el);
  }

  function fit(): void {
    const camera = viewer?.camera;
    if (!viewer || !camera || !fitted || !viewer.clientHeight) return;
    viewer.camera = fitAbove(camera, fitted.center, fitted.radius, viewer.clientWidth, viewer.clientHeight, HINT_ROOM);
  }

  function loaded({ size, model }: VoidModelViewerLoadDetail): void {
    const camera = viewer?.camera;
    const radius = Math.hypot(size.x, size.y, size.z) / 2;
    if (hint() && camera && !fitted) {
      fitted = { center: camera.target, radius, top: size.z };
      fit();
    } else if (fitted && radius > fitted.radius) {
      // Later revisions keep the view, unless they outgrow it. The 3D view sees to that itself, but not once its camera
      // was set, as it is here. A part grows up from the plate.
      const { center, top } = fitted;
      fitted = { center: { ...center, z: center.z + (size.z - top) / 2 }, radius, top: size.z };
      fit();
    }
    settled(model, null);
  }

  function touched(): void {
    fitted = undefined;
    if (!hint()) return;
    setHint(false);
    saveHintDone();
  }

  const running = () => props.design.kind !== 'artifact' && props.design.status !== 'ended';
  const over = () =>
    props.design.kind !== 'artifact' && props.design.status === 'ended' && (!props.design.endedSnapshotAttachmentId || noSnapshot());

  return (
    <div class="sf-design-view" data-shown={shown() ?? undefined}>
      <Show when={running()}>
        <LiveDesignPreview design={props.design} connected={props.designs.connected()} onGone={props.onGone} />
      </Show>
      <Show when={!shown() && !running()}>
        <div class="sf-design-view__empty">
          <Show when={over()} fallback={<LiveDesignIcon icon={designIcon(props.design, props.designs.fileOf(props.design))} />}>
            <p class="sf-design-view__note">This page is no longer running.</p>
          </Show>
        </div>
      </Show>
      <Show when={model()}>
        {(m) => (
          <div
            class="sf-design-view__model"
            ref={[
              domEvent('pointerdown', touched, { capture: true, passive: true }),
              domEvent('wheel', touched, { capture: true, passive: true }),
            ]}
          >
            <void-model-viewer
              live
              hide-dimensions
              format={m().format}
              aria-label={`${props.design.title} in 3D`}
              prop:model={m().data}
              ref={[
                adopt,
                domEvent('void-load' as 'load', (e) => loaded((e as unknown as CustomEvent<VoidModelViewerLoadDetail>).detail)),
                // Not fired for a camera set here: the reader moved it, with the keyboard too.
                domEvent('void-camera-change' as 'change', () => (fitted = undefined)),
                domEvent('void-error', (e) => {
                  // The view comes back by itself after the browser took its context away.
                  if (e.detail.code !== 'CONTEXT_LOST') settled(e.detail.model, new DesignError(e.detail.code, e.detail.message));
                }),
              ]}
            >
              <void-model-viewer-actions>
                <button type="button" data-action="frame" data-when="outside">Show all</button>
              </void-model-viewer-actions>
            </void-model-viewer>
            <Show when={hint()}>
              <p class="sf-design-view__hint">{coarsePointer() ? 'Drag to turn, pinch to zoom' : 'Drag to turn, scroll to zoom'}</p>
            </Show>
          </div>
        )}
      </Show>
      <Switch>
        <Match when={shown() === 'image' && image()}>
          {(src) => <img class="sf-design-view__image" src={src()} alt={props.design.title} />}
        </Match>
        <Match when={shown() === 'page' && page()} keyed>
          {(src) => (
            <iframe class="sf-design-view__page" sandbox="" referrerpolicy="no-referrer" src={src} title={props.design.title} />
          )}
        </Match>
      </Switch>
    </div>
  );
}
