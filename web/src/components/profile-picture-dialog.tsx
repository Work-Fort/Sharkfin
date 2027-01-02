// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal, onCleanup, untrack } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { SharkfinClient, User } from '@workfort/sharkfin-client';
import { CENTERED, CIRCLE, MAX_ZOOM, clampCrop, cropPicture, drawnSize, zoomTo, type Crop } from '../lib/crop';
import { errorText } from '../lib/error-text';
import { domEvent, voidEvents } from '../lib/void-events';
import { PersonAvatar } from './sender-avatar';

interface ProfilePictureDialogProps {
  open: boolean;
  client: Pick<SharkfinClient, 'setMyAvatar' | 'removeMyAvatar'>;
  username: string;
  user?: User;
  /** The avatar that was set, or none. */
  onSaved: (avatar: Pick<User, 'avatarRef' | 'avatarUrl'>) => void;
  onClose: () => void;
}

const TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
const MAX_BYTES = 10 * 1024 * 1024;
const WRONG_FILE = 'Choose a PNG, JPEG, WebP or GIF picture of up to 10 MB.';
/** How far an arrow key moves the picture, as a part of the stage; with Shift, four times that. */
const KEY_STEP = 0.02;

const ARROWS: Record<string, [number, number]> = {
  ArrowLeft: [-1, 0],
  ArrowRight: [1, 0],
  ArrowUp: [0, -1],
  ArrowDown: [0, 1],
};

const mountains = (size: number): JSX.Element => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M2 19 9 7l4.5 7.5L16 11l6 8z" />
  </svg>
);

interface Picture {
  url: string;
  img: HTMLImageElement;
  /** Chosen now, so there is something to save. */
  chosen: boolean;
}

function decode(blob: Blob, chosen: boolean): Promise<Picture> {
  const url = URL.createObjectURL(blob);
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve({ url, img, chosen });
    img.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error(WRONG_FILE));
    };
    img.src = url;
  });
}

export function ProfilePictureDialog(props: ProfilePictureDialogProps) {
  const [picture, setPictureSignal] = createSignal<Picture | null>(null);
  const [crop, setCrop] = createSignal<Crop>(CENTERED);
  const [moved, setMoved] = createSignal(false);
  const [removed, setRemoved] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  let fileEl!: HTMLInputElement;
  let stageEl: HTMLElement | undefined;
  /** Counts what is loaded: an answer that comes after another choice, or after closing, is dropped. */
  let load = 0;
  let shownUrl = '';

  function setPicture(next: Picture | null) {
    if (shownUrl) URL.revokeObjectURL(shownUrl);
    shownUrl = next?.url ?? '';
    setPictureSignal(next);
    setCrop(CENTERED);
    setMoved(false);
  }
  onCleanup(() => {
    load++;
    if (shownUrl) URL.revokeObjectURL(shownUrl);
  });

  createEffect(
    () => props.open,
    (open) => {
      const mine = ++load;
      setPicture(null);
      setRemoved(false);
      setError('');
      setSaving(false);
      const url = untrack(() => props.user?.avatarUrl);
      if (!open || !url) return;
      // Read as a file: a picture from another address can't be cropped. Where that is refused, the avatar is only shown.
      void fetch(url, { credentials: 'same-origin' })
        .then((res) => (res.ok ? res.blob() : Promise.reject(new Error())))
        .then((blob) => decode(blob, false))
        .then((p) => (mine === load ? setPicture(p) : URL.revokeObjectURL(p.url)))
        .catch(() => {});
    },
  );

  const hasPicture = () => Boolean(picture()) || (Boolean(props.user?.avatarUrl) && !removed());
  const canSave = () => !saving() && (removed() ? Boolean(props.user?.avatarUrl) : Boolean(picture()?.chosen || moved()));

  async function choose(file: File | undefined) {
    if (!file) return;
    setError('');
    if (!TYPES.includes(file.type) || file.size > MAX_BYTES) {
      setError(WRONG_FILE);
      return;
    }
    const mine = ++load;
    try {
      const next = await decode(file, true);
      if (mine !== load) return URL.revokeObjectURL(next.url);
      setPicture(next);
      setRemoved(false);
    } catch (err) {
      if (mine === load) setError(errorText(err, WRONG_FILE));
    }
  }

  function remove() {
    load++;
    setError('');
    setPicture(null);
    setRemoved(true);
  }

  async function save() {
    if (!canSave()) return;
    setSaving(true);
    setError('');
    try {
      const p = picture();
      if (p) props.onSaved(await props.client.setMyAvatar(await cropPicture(p.img, crop())));
      else {
        await props.client.removeMyAvatar();
        props.onSaved({});
      }
      props.onClose();
    } catch (err) {
      setError(errorText(err, 'The picture could not be saved.'));
    } finally {
      setSaving(false);
    }
  }

  const size = () => {
    const img = picture()!.img;
    return { width: img.naturalWidth, height: img.naturalHeight };
  };
  function update(next: (crop: Crop) => Crop) {
    setCrop((c) => next(c));
    setMoved(true);
  }
  const moveBy = (x: number, y: number) => update((c) => clampCrop(size(), { ...c, x: c.x + x, y: c.y + y }));
  const zoomBy = (factor: number) => update((c) => zoomTo(size(), c, c.zoom * factor));

  // One pointer moves the picture; two also zoom it by how far apart they are.
  const pointers = new Map<number, { x: number; y: number }>();
  const grip = () => {
    const all = [...pointers.values()];
    const x = all.reduce((sum, p) => sum + p.x, 0) / all.length;
    const y = all.reduce((sum, p) => sum + p.y, 0) / all.length;
    return { x, y, apart: all.length > 1 ? Math.hypot(all[0]!.x - all[1]!.x, all[0]!.y - all[1]!.y) : 0 };
  };
  function onPointerMove(e: PointerEvent) {
    if (!pointers.has(e.pointerId) || !stageEl || !picture()) return;
    const before = grip();
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const after = grip();
    const side = stageEl.clientWidth || 1;
    if (before.apart && after.apart) zoomBy(after.apart / before.apart);
    moveBy((after.x - before.x) / side, (after.y - before.y) / side);
  }

  const drawn = () => {
    const { width, height } = drawnSize(size(), crop().zoom);
    return {
      width: `${width * 100}%`,
      height: `${height * 100}%`,
      left: `${(0.5 + crop().x - width / 2) * 100}%`,
      top: `${(0.5 + crop().y - height / 2) * 100}%`,
    };
  };

  return (
    <void-dialog
      class="sf-picture-dialog"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', {
        'void-close': (e) => {
          if (e.target === e.currentTarget) props.onClose();
        },
      })}
    >
      <void-dialog-title>Profile picture</void-dialog-title>
      <void-dialog-body>
        <div class="sf-picture">
          <Show
            when={picture()}
            fallback={
              <div class="sf-picture__current">
                <PersonAvatar class="sf-picture__avatar" size="lg" username={props.username} user={removed() && props.user ? { ...props.user, avatarUrl: undefined } : props.user} />
              </div>
            }
          >
            {(p) => (
              <>
                <div
                  ref={[
                    (el: HTMLElement) => (stageEl = el),
                    // Not passive: the page must not scroll under it.
                    domEvent('wheel', (e) => {
                      e.preventDefault();
                      zoomBy(Math.exp(-e.deltaY / 400));
                    }, { passive: false }),
                  ]}
                  class="sf-picture__stage"
                  role="group"
                  tabindex={0}
                  aria-label="Profile picture"
                  aria-describedby="sf-picture-help"
                  onPointerDown={(e) => {
                    e.currentTarget.setPointerCapture?.(e.pointerId);
                    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
                  }}
                  onPointerMove={onPointerMove}
                  onPointerUp={(e) => pointers.delete(e.pointerId)}
                  onPointerCancel={(e) => pointers.delete(e.pointerId)}
                  onKeyDown={(e) => {
                    const arrow = ARROWS[e.key];
                    if (!arrow) return;
                    e.preventDefault();
                    const step = KEY_STEP * (e.shiftKey ? 4 : 1);
                    moveBy(arrow[0] * step, arrow[1] * step);
                  }}
                >
                  <img class="sf-picture__img" src={p().url} alt="" draggable="false" style={drawn()} />
                  <span class="sf-picture__circle" style={{ width: `${CIRCLE * 100}%` }} />
                </div>
                <div class="sf-picture__zoom">
                  {mountains(14)}
                  <void-slider
                    aria-label="Zoom"
                    min={100}
                    max={MAX_ZOOM * 100}
                    value={Math.round(crop().zoom * 100)}
                    ref={voidEvents('void-slider', {
                      'void-input': (e) => {
                        const zoom = e.detail.value / 100;
                        update((c) => zoomTo(size(), c, zoom));
                      },
                    })}
                  />
                  {mountains(22)}
                </div>
                <div id="sf-picture-help" class="sf-picture__help sf-muted">Drag the picture to move it.</div>
              </>
            )}
          </Show>
          <Show when={error()}>
            <div class="sf-picture__error" role="alert">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 3 2 20.5h20zM12 10v4.5M12 17.5v.01" />
              </svg>
              <span>{error()}</span>
            </div>
          </Show>
        </div>
        <input
          ref={(el) => (fileEl = el)}
          type="file"
          hidden
          accept={TYPES.join(',')}
          aria-label="Choose a picture"
          onChange={(e) => {
            const file = e.currentTarget.files?.[0];
            // The same file can be chosen again.
            e.currentTarget.value = '';
            void choose(file);
          }}
        />
      </void-dialog-body>
      <void-dialog-actions class="sf-dialog-split">
        <void-button variant="outline" disabled={saving() || undefined} ref={voidEvents('void-button', { 'void-click': () => fileEl.click() })}>
          {hasPicture() ? 'Choose another picture' : 'Choose a picture'}
        </void-button>
        <Show when={hasPicture()}>
          <void-button variant="outline" disabled={saving() || undefined} ref={voidEvents('void-button', { 'void-click': remove })}>
            Remove
          </void-button>
        </Show>
        <void-button class="sf-dialog-split__end" variant="outline" disabled={saving() || undefined} ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button variant="filled" disabled={!canSave() || undefined} ref={voidEvents('void-button', { 'void-click': () => void save() })}>
          Save
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
