// SPDX-License-Identifier: Apache-2.0
import { createSignal, onSettled } from 'solid-js';
import { detectTouchPrimary, isAndroidApp, isDesktopApp } from './device';

/** `user` is the front camera, `environment` the back one. */
export type Facing = 'user' | 'environment';
/** Which camera to open. An exact facing fails when no camera reports it. */
export type CameraChoice = { facing: Facing; exact?: boolean } | { deviceId: string };

const mediaDevices = (): MediaDevices | undefined =>
  typeof navigator === 'undefined' ? undefined : (navigator.mediaDevices as MediaDevices | undefined);

/** The cameras of this device. Without permission browsers leave out their names, and may list only one. */
export async function listCameras(): Promise<MediaDeviceInfo[]> {
  const media = mediaDevices();
  if (!media?.getUserMedia || !media.enumerateDevices) return [];
  try {
    return (await media.enumerateDevices()).filter((d) => d.kind === 'videoinput');
  } catch {
    return [];
  }
}

/** Calls back when a camera is plugged in or taken out. Returns how to stop. */
export function onCamerasChanged(changed: () => void): () => void {
  const media = mediaDevices();
  media?.addEventListener?.('devicechange', changed);
  return () => media?.removeEventListener?.('devicechange', changed);
}

/** Whether there is a camera, kept up to date. False until the browser has answered. */
export function createCameraAvailable(): () => boolean {
  const [available, setAvailable] = createSignal(false);
  onSettled(() => {
    let disposed = false;
    const check = () =>
      void listCameras().then((cameras) => {
        if (!disposed) setAvailable(cameras.length > 0);
      });
    check();
    const stop = onCamerasChanged(check);
    // A phone's WebView may list no camera at first, and not say when it does.
    const recheck = () => {
      if (!document.hidden && !available()) check();
    };
    document.addEventListener('visibilitychange', recheck);
    window.addEventListener('focus', recheck);
    return () => {
      disposed = true;
      stop();
      document.removeEventListener('visibilitychange', recheck);
      window.removeEventListener('focus', recheck);
    };
  });
  return available;
}

const SIZE = { width: { ideal: 1920 }, height: { ideal: 1080 } };

/** Opens the first of the choices that exists. Anything else than a missing camera fails at once. */
export async function openCamera(choices: readonly CameraChoice[]): Promise<{ stream: MediaStream; choice: CameraChoice }> {
  const media = mediaDevices();
  if (!media?.getUserMedia) throw new Error('This browser has no camera support.');
  for (const [i, choice] of choices.entries()) {
    const which =
      'deviceId' in choice
        ? { deviceId: { exact: choice.deviceId } }
        : { facingMode: choice.exact ? { exact: choice.facing } : { ideal: choice.facing } };
    try {
      return { stream: await media.getUserMedia({ video: { ...SIZE, ...which }, audio: false }), choice };
    } catch (err) {
      const missing = ['OverconstrainedError', 'NotFoundError'].includes(errorName(err));
      if (!missing || i === choices.length - 1) throw err;
    }
  }
  throw new Error('No camera was asked for.');
}

/** Where a camera points. Laptop cameras seldom say, and those face the person. */
export function cameraFacing(track: MediaStreamTrack): Facing {
  const { facingMode } = track.getSettings();
  if (facingMode === 'user' || facingMode === 'environment') return facingMode;
  if (/\b(back|rear|environment)\b/i.test(track.label)) return 'environment';
  if (/\b(front|user)\b/i.test(track.label)) return 'user';
  return detectTouchPrimary() ? 'environment' : 'user';
}

/** The camera has a light that the page can switch. */
export function hasTorch(track: MediaStreamTrack): boolean {
  return (track.getCapabilities?.() as { torch?: unknown } | undefined)?.torch === true;
}

export function setTorch(track: MediaStreamTrack, torch: boolean): Promise<void> {
  return track.applyConstraints({ advanced: [{ torch } as MediaTrackConstraintSet] });
}

const errorName = (err: unknown) => String((err as { name?: unknown } | null)?.name ?? '');

/** Why the camera didn't start, and what to do about it. */
export function cameraErrorMessage(err: unknown): string {
  switch (errorName(err)) {
    case 'NotAllowedError':
    case 'PermissionDeniedError':
    case 'SecurityError':
      if (isAndroidApp()) return 'Allow camera access for WorkFort in your phone settings, then try again.';
      if (isDesktopApp()) return 'Allow camera access for WorkFort in your system settings, then try again.';
      return 'Allow camera access in your browser, then try again.';
    case 'NotFoundError':
    case 'DevicesNotFoundError':
      return 'No camera was found on this device.';
  }
  return 'The camera could not be started. Try again or choose a file.';
}

/** photo-YYYYMMDD-HHMMSS.jpg, in local time. */
export function photoName(date: Date): string {
  const two = (n: number) => String(n).padStart(2, '0');
  const day = `${date.getFullYear()}${two(date.getMonth() + 1)}${two(date.getDate())}`;
  return `photo-${day}-${two(date.getHours())}${two(date.getMinutes())}${two(date.getSeconds())}.jpg`;
}
