// SPDX-License-Identifier: Apache-2.0
import { For, Match, Show, Switch, createEffect, createSignal, onCleanup, onSettled } from 'solid-js';
import type { JSX } from '@solidjs/web';
import {
  cameraErrorMessage,
  cameraFacing,
  hasTorch,
  listCameras,
  onCamerasChanged,
  openCamera,
  photoName,
  setTorch,
  type CameraChoice,
  type Facing,
} from '../lib/camera';
import { detectCompactViewport, detectTouchPrimary } from '../lib/device';
import { domEvent, voidEvents } from '../lib/void-events';

interface CameraDialogProps {
  /** The photo was accepted. */
  onPhoto: (file: File) => void;
  /** Offered when the camera doesn't start. Called from the click, so it may open the file picker. */
  onChooseFile: () => void;
  onClose: () => void;
}

type Phase = 'live' | 'review' | 'error';

const icon = (paths: JSX.Element) => (
  <svg class="sf-camera__icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    {paths}
  </svg>
);

/**
 * Takes a photo. Mounted only while it is open. The camera runs only while the live picture is on screen:
 * it stops with the photo, on closing, and while the app is in the background.
 */
export function CameraDialog(props: CameraDialogProps) {
  let dialogEl: HTMLElement | undefined;
  let video!: HTMLVideoElement;
  let stream: MediaStream | undefined;
  let photo: File | undefined;
  let photoObjectUrl: string | undefined;
  /** Counts what makes an answer still on its way outdated: another start, the photo, closing. */
  let session = 0;
  /** Stopped because the app went to the background. */
  let paused = false;
  // Phones start with the back camera, laptops with the one that faces the person.
  const first: CameraChoice = { facing: detectTouchPrimary() || detectCompactViewport() ? 'environment' : 'user' };
  /** The camera in use, for starting it again. */
  let choice: CameraChoice = first;

  let phaseNow: Phase = 'live';
  const [phase, setPhaseSignal] = createSignal<Phase>('live');
  const setPhase = (next: Phase) => {
    phaseNow = next;
    setPhaseSignal(next);
  };
  const [phone, setPhone] = createSignal(detectCompactViewport());
  /** The live picture is showing. */
  const [ready, setReady] = createSignal(false);
  const [facing, setFacing] = createSignal<Facing>('environment');
  const [cameras, setCameras] = createSignal<MediaDeviceInfo[]>([]);
  const [deviceId, setDeviceId] = createSignal('');
  const [torchOffered, setTorchOffered] = createSignal(false);
  const [torchOn, setTorchOn] = createSignal(false);
  const [photoUrl, setPhotoUrl] = createSignal('');
  const [error, setError] = createSignal('');

  const stopTracks = (s: MediaStream | undefined) => s?.getTracks().forEach((t) => t.stop());
  // No signals here: Solid forbids writing them during cleanup, which also calls this.
  const stopCamera = () => {
    stopTracks(stream);
    stream = undefined;
  };
  const dropPhoto = () => {
    if (photoObjectUrl) URL.revokeObjectURL(photoObjectUrl);
    photoObjectUrl = undefined;
    photo = undefined;
  };
  const fail = (err: unknown) => {
    stopCamera();
    setError(cameraErrorMessage(err));
    setPhase('error');
  };

  const refreshCameras = async () => {
    const mine = session;
    const found = await listCameras();
    if (mine === session) setCameras(found);
  };

  /** Starts the first of these cameras that exists. */
  const start = async (...choices: CameraChoice[]) => {
    const mine = ++session;
    stopCamera();
    paused = false;
    setReady(false);
    setTorchOffered(false);
    setTorchOn(false);
    setPhase('live');
    try {
      const opened = await openCamera(choices);
      if (mine !== session) return stopTracks(opened.stream);
      choice = opened.choice;
      // Android's own permission question can put the app in the background.
      if (document.visibilityState === 'hidden') {
        stopTracks(opened.stream);
        paused = true;
        return;
      }
      stream = opened.stream;
      const track = stream.getVideoTracks()[0]!;
      // Unplugged, or taken away by the system. Not sent for our own stop().
      track.addEventListener('ended', () => {
        if (mine === session) fail(undefined);
      });
      setFacing(cameraFacing(track));
      setDeviceId(track.getSettings().deviceId ?? '');
      setTorchOffered(hasTorch(track));
      video.srcObject = stream;
      void video.play()?.catch(() => {});
      void refreshCameras();
    } catch (err) {
      if (mine === session) fail(err);
    }
  };
  const restart = () => void start(choice, first);

  const onFrame = () => {
    const track = stream?.getVideoTracks()[0];
    if (!track || !video.videoWidth) return;
    setReady(true);
    // Some phones know about the light only once the picture runs.
    setTorchOffered(hasTorch(track));
  };

  const takePhoto = () => {
    if (!stream || !ready() || !video.videoWidth) return;
    const canvas = document.createElement('canvas');
    canvas.width = video.videoWidth;
    canvas.height = video.videoHeight;
    // As the camera sees it: only the live picture of the front camera is mirrored, by CSS.
    canvas.getContext('2d')?.drawImage(video, 0, 0);
    const mine = ++session;
    stopCamera();
    canvas.toBlob(
      (blob) => {
        if (mine !== session) return;
        if (!blob) return fail(undefined);
        photo = new File([blob], photoName(new Date()), { type: 'image/jpeg' });
        photoObjectUrl = URL.createObjectURL(photo);
        setPhotoUrl(photoObjectUrl);
        setPhase('review');
      },
      'image/jpeg',
      0.92,
    );
  };
  const retake = () => {
    dropPhoto();
    restart();
  };
  const usePhoto = () => {
    if (photo) props.onPhoto(photo);
  };

  const flip = () => {
    const track = stream?.getVideoTracks()[0];
    if (!track || !ready()) return;
    const choices: CameraChoice[] = [];
    // Phones have several back cameras: turn around by direction, and go through the list only without one.
    if (track.getSettings().facingMode) choices.push({ facing: facing() === 'user' ? 'environment' : 'user', exact: true });
    const list = cameras();
    const next = list[(list.findIndex((c) => c.deviceId === deviceId()) + 1) % list.length];
    if (next?.deviceId) choices.push({ deviceId: next.deviceId });
    void start(...choices, first);
  };

  const toggleTorch = async () => {
    const track = stream?.getVideoTracks()[0];
    if (!track) return;
    const on = !torchOn();
    try {
      await setTorch(track, on);
      if (track === stream?.getVideoTracks()[0]) setTorchOn(on);
    } catch {
      // The light stays as it was, and so does the button.
    }
  };

  /** A camera's name without the USB numbers Chrome adds. */
  const cameraName = (camera: MediaDeviceInfo, i: number) =>
    camera.label.replace(/\s*\([0-9a-f]{4}:[0-9a-f]{4}\)$/i, '') || `Camera ${i + 1}`;

  onSettled(() => {
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') {
        if (!stream) return;
        session++;
        stopCamera();
        setReady(false);
        paused = true;
      } else if (paused && phaseNow === 'live') {
        restart();
      }
    };
    const narrow = window.matchMedia?.('(max-width: 640px)');
    const onViewport = () => setPhone(detectCompactViewport());
    document.addEventListener('visibilitychange', onVisibility);
    narrow?.addEventListener?.('change', onViewport);
    const stopWatching = onCamerasChanged(() => void refreshCameras());
    void start(first);
    return () => {
      document.removeEventListener('visibilitychange', onVisibility);
      narrow?.removeEventListener?.('change', onViewport);
      stopWatching();
    };
  });
  onCleanup(() => {
    session++;
    stopCamera();
    dropPhoto();
  });

  // The button that had focus goes away with each step: focus moves to the main one of the next.
  createEffect(phase, () => {
    queueMicrotask(() => dialogEl?.querySelector<HTMLElement>('[data-camera-main]')?.focus());
  });

  const pageTheme = document.documentElement.getAttribute('data-void-theme') ?? undefined;
  const shutter = () => (
    <button
      type="button"
      class="sf-camera__shutter"
      aria-label="Take photo"
      aria-disabled={ready() ? undefined : 'true'}
      data-camera-main
      onClick={takePhoto}
    />
  );
  const spacer = () => <span class="sf-camera__spacer" />;

  // On a phone the camera is black whatever the app's theme, so its buttons take the dark colors.
  return (
    <void-dialog
      class={`sf-camera${phone() ? ' sf-camera--phone' : ''}`}
      data-theme={phone() ? 'dark' : undefined}
      data-void-theme={phone() ? pageTheme : undefined}
      open
      ref={[
        (el: HTMLElement) => {
          dialogEl = el;
        },
        voidEvents('void-dialog', {
          'void-close': (e) => {
            // The camera list closes too.
            if (e.target === e.currentTarget) props.onClose();
          },
        }),
      ]}
    >
      <void-dialog-title>Take a photo</void-dialog-title>
      <void-dialog-body class="sf-camera__stage">
        <video
          class={`sf-camera__picture${facing() === 'user' ? ' sf-camera__picture--mirrored' : ''}`}
          hidden={phase() !== 'live'}
          autoplay
          playsinline
          ref={[
            (el: HTMLVideoElement) => {
              video = el;
              el.muted = true;
            },
            domEvent('loadeddata', onFrame),
          ]}
        />
        <Show when={phase() === 'review'}>
          <img class="sf-camera__picture sf-camera__picture--photo" src={photoUrl()} alt="Your photo" />
        </Show>
        <Show when={phase() === 'error'}>
          <div class="sf-camera__error" role="alert">
            <span class="sf-camera__error-icon">
              {icon(
                <path d="M3 3l18 18M9.5 5h5l1.75 2.5H19A2 2 0 0 1 21 9.5V17M18 19.5H5a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.25M14.6 15.6A3.25 3.25 0 0 1 10 11" />,
              )}
            </span>
            <h3 class="sf-camera__error-title">Chat can't use the camera</h3>
            <p class="sf-camera__error-text">{error()}</p>
          </div>
        </Show>
      </void-dialog-body>
      <void-dialog-actions class={`sf-camera__bar${phase() === 'live' ? ' sf-camera__bar--live' : ''}`}>
        <Switch>
          <Match when={phase() === 'live' && phone()}>
            <Show when={torchOffered()} fallback={spacer()}>
              <button
                type="button"
                class="sf-camera__round"
                aria-label="Flash"
                aria-pressed={torchOn() ? 'true' : 'false'}
                onClick={() => void toggleTorch()}
              >
                {icon(<path d="M13 2.5 5 13.5h6l-1 8 8-11h-6z" />)}
              </button>
            </Show>
            {shutter()}
            <Show when={cameras().length > 1} fallback={spacer()}>
              <button type="button" class="sf-camera__round" aria-label="Switch camera" onClick={flip}>
                {icon(
                  <>
                    <path d="M9.5 5h5l1.75 2.5H19a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.75z" />
                    <path d="M8.75 12.75a3.4 3.4 0 0 1 6-1.5M15 9.5v2h-2M15.25 13.75a3.4 3.4 0 0 1-6 1.5M9 17v-2h2" />
                  </>,
                )}
              </button>
            </Show>
          </Match>
          <Match when={phase() === 'live'}>
            <Show when={cameras().length > 1} fallback={spacer()}>
              <void-select
                class="sf-camera__select"
                aria-label="Camera"
                value={deviceId()}
                ref={voidEvents('void-select', {
                  'void-change': (e) => {
                    if (e.detail.value && e.detail.value !== deviceId()) void start({ deviceId: e.detail.value }, first);
                  },
                })}
              >
                <select value={deviceId()}>
                  <For each={cameras()}>{(camera, i) => <option value={camera.deviceId}>{cameraName(camera, i())}</option>}</For>
                </select>
              </void-select>
            </Show>
            {shutter()}
            {spacer()}
          </Match>
          <Match when={phase() === 'review'}>
            <void-button variant="outline" ref={voidEvents('void-button', { 'void-click': retake })}>
              Retake
            </void-button>
            <void-button
              variant="filled"
              color="success"
              data-camera-main
              ref={voidEvents('void-button', { 'void-click': usePhoto })}
            >
              Use photo
            </void-button>
          </Match>
          <Match when={phase() === 'error'}>
            <void-button variant="outline" ref={voidEvents('void-button', { 'void-click': () => props.onChooseFile() })}>
              Choose a file
            </void-button>
            <void-button
              variant="filled"
              color="success"
              data-camera-main
              ref={voidEvents('void-button', { 'void-click': restart })}
            >
              Try again
            </void-button>
          </Match>
        </Switch>
      </void-dialog-actions>
    </void-dialog>
  );
}
