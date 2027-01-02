// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { InputBar } from '../../src/components/input-bar';
import { photoName } from '../../src/lib/camera';
import { isUnsafeToReload } from '../../src/lib/rollout';

interface FakeCamera {
  deviceId: string;
  label: string;
  facingMode?: string;
  torch?: boolean;
}
const FRONT: FakeCamera = { deviceId: 'front', label: 'Front Camera', facingMode: 'user' };
const BACK: FakeCamera = { deviceId: 'back', label: 'Back Camera', facingMode: 'environment', torch: true };
const LAPTOP: FakeCamera = { deviceId: 'laptop', label: 'Laptop camera (046d:0825)' };
const DESK: FakeCamera = { deviceId: 'desk', label: 'Desk camera' };

const named = (name: string) => Object.assign(new Error(name), { name });

class FakeTrack extends EventTarget {
  readyState = 'live';
  label: string;
  applyConstraints = vi.fn(async () => {});
  constructor(readonly camera: FakeCamera) {
    super();
    this.label = camera.label;
  }
  stop = vi.fn(() => {
    this.readyState = 'ended';
  });
  getSettings = () => ({ deviceId: this.camera.deviceId, facingMode: this.camera.facingMode });
  getCapabilities = () => ({ torch: this.camera.torch });
}

let cameras: FakeCamera[] = [];
let tracks: FakeTrack[] = [];
let failure: Error | undefined;
/** Holds back getUserMedia's answer. */
let gate: Promise<void> | undefined;
let drawn: unknown[][] = [];
let visibility = 'visible';
let compact = false;
const devices = Object.assign(new EventTarget(), {
  enumerateDevices: async () => [{ kind: 'audioinput', deviceId: 'mic', label: '' }, ...cameras.map((c) => ({ ...c, kind: 'videoinput' }))],
  getUserMedia: vi.fn(async ({ video }: { video: any }) => {
    await gate;
    if (failure) throw failure;
    const { exact, ideal } = video.facingMode ?? {};
    const camera = video.deviceId
      ? cameras.find((c) => c.deviceId === video.deviceId.exact)
      : (cameras.find((c) => c.facingMode === (exact ?? ideal)) ?? (exact ? undefined : cameras[0]));
    if (!camera) throw named('OverconstrainedError');
    const track = new FakeTrack(camera);
    tracks.push(track);
    return { getTracks: () => [track], getVideoTracks: () => [track] };
  }),
});

const settle = async () => {
  for (let i = 0; i < 4; i++) await new Promise((r) => setTimeout(r));
  flush();
};
const running = () => tracks.filter((t) => t.readyState === 'live');

let dispose: (() => void) | undefined;
let el: HTMLElement;
const browse = vi.fn();
const add = vi.fn((_channel: string, _files: File[]) => ({ added: [], rejected: [] }));

const button = (name: string) =>
  [...el.querySelectorAll<HTMLElement>('button, void-button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name);
const press = async (name: string) => {
  const b = button(name)!;
  if (b.localName === 'void-button') b.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  else b.click();
  await settle();
};
const dialog = () => el.querySelector<HTMLElement>('void-dialog');
const video = () => el.querySelector('video')!;
const text = () => el.querySelector('.sf-camera__error')?.textContent ?? '';
const firstFrame = async () => {
  video().dispatchEvent(new Event('loadeddata'));
  await settle();
};
async function setup() {
  el = document.body.appendChild(document.createElement('div'));
  const uploads = { items: () => [], add, remove: vi.fn(), retry: vi.fn(), sendBlocker: () => undefined, canSend: () => false };
  const media = { canUpload: () => true, maxUploadBytes: () => 1024 * 1024 };
  dispose = render(() => <InputBar channel="general" onSend={() => {}} uploads={uploads as never} media={media} />, el);
  (el.querySelector('void-dropzone') as any).browse = browse;
  await settle();
}
async function choose(value: string) {
  el.querySelector('.sf-attach-menu')!.dispatchEvent(new CustomEvent('void-open'));
  await settle();
  el.querySelector('.sf-attach-menu void-menu')!.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value } }));
  await settle();
}
async function openCamera() {
  await setup();
  await choose('camera');
  if (running().length > 0) await firstFrame();
}
const hide = async (state: string) => {
  visibility = state;
  document.dispatchEvent(new Event('visibilitychange'));
  await settle();
};

beforeEach(() => {
  cameras = [LAPTOP];
  tracks = [];
  failure = undefined;
  gate = undefined;
  drawn = [];
  visibility = 'visible';
  compact = false;
  vi.clearAllMocks();
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === '(max-width: 640px)' && compact,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: devices });
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility });
  Object.defineProperty(HTMLVideoElement.prototype, 'videoWidth', { configurable: true, get: () => 1280 });
  Object.defineProperty(HTMLVideoElement.prototype, 'videoHeight', { configurable: true, get: () => 720 });
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue();
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    drawImage: (...args: unknown[]) => drawn.push(args),
  } as never);
  vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation((done, type) => done(new Blob(['jpeg'], { type })));
  URL.createObjectURL = vi.fn(() => 'blob:photo');
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  dispose?.();
  dispose = undefined;
  el.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (navigator as any).mediaDevices;
  delete (document as any).visibilityState;
  delete (window as any).WorkFortAndroid;
  delete window.__WORKFORT_MEDIA__;
});

describe('paperclip', () => {
  it('opens the files directly without a camera, also where the browser has no camera support', async () => {
    cameras = [];
    await setup();
    expect(el.querySelector('void-dropzone-trigger [aria-label="Attach files"]')).toBeTruthy();
    expect(el.querySelector('.sf-attach-menu')).toBeNull();
    dispose!();
    el.remove();
    delete (navigator as any).mediaDevices;
    await setup();
    expect(el.querySelector('void-dropzone-trigger [aria-label="Attach files"]')).toBeTruthy();
  });

  it('offers Files and Camera with one, and follows cameras coming and going', async () => {
    await setup();
    expect(el.querySelector('void-dropzone-trigger')).toBeNull();
    el.querySelector('.sf-attach-menu')!.dispatchEvent(new CustomEvent('void-open'));
    await settle();
    expect([...el.querySelectorAll('.sf-attach-menu void-menu-item')].map((i) => i.textContent!.trim())).toEqual(['Files', 'Camera']);
    await choose('files');
    expect(browse).toHaveBeenCalledOnce();
    expect(dialog()).toBeNull();
    expect(devices.getUserMedia).not.toHaveBeenCalled();

    cameras = [];
    devices.dispatchEvent(new Event('devicechange'));
    await settle();
    expect(el.querySelector('void-dropzone-trigger [aria-label="Attach files"]')).toBeTruthy();
  });

  it.each([
    ['visibilitychange', () => document],
    ['focus', () => window],
  ] as const)('looks for a camera again on %s when it found none', async (event, target) => {
    cameras = [];
    await setup();
    expect(el.querySelector('.sf-attach-menu')).toBeNull();
    cameras = [LAPTOP];
    target().dispatchEvent(new Event(event));
    await settle();
    expect(el.querySelector('.sf-attach-menu')).toBeTruthy();
  });
});

describe('camera', () => {
  it('asks for video only and keeps the page from reloading while open', async () => {
    await openCamera();
    expect(devices.getUserMedia).toHaveBeenCalledWith(expect.objectContaining({ audio: false }));
    expect(isUnsafeToReload()).toBe(true);
    await press('Take photo');
    expect(isUnsafeToReload()).toBe(true);
  });

  it('mirrors the front camera on screen but not in the photo, and not the back camera', async () => {
    compact = true;
    cameras = [BACK, FRONT];
    await openCamera();
    const mirrored = () => video().classList.contains('sf-camera__picture--mirrored');
    expect(mirrored()).toBe(false);
    await press('Switch camera');
    await firstFrame();
    expect(running().map((t) => t.camera)).toEqual([FRONT]);
    expect(mirrored()).toBe(true);
    await press('Take photo');
    // The context has only drawImage: a flip with scale() would throw.
    expect(drawn).toEqual([[video(), 0, 0]]);
    expect(el.querySelector('.sf-camera__picture--photo')!.classList.contains('sf-camera__picture--mirrored')).toBe(false);
  });

  it('goes to the next camera where none says which way it points', async () => {
    compact = true;
    cameras = [LAPTOP, DESK];
    await openCamera();
    await press('Switch camera');
    expect(running().map((t) => t.camera)).toEqual([DESK]);
  });

  it('offers the flash only on a camera that has one', async () => {
    compact = true;
    cameras = [BACK, FRONT];
    await openCamera();
    await press('Flash');
    expect(running()[0]!.applyConstraints).toHaveBeenCalledWith({ advanced: [{ torch: true }] });
    expect(button('Flash')!.getAttribute('aria-pressed')).toBe('true');
    await press('Switch camera');
    await firstFrame();
    expect(button('Flash')).toBeUndefined();
    expect(el.querySelectorAll('.sf-camera__spacer')).toHaveLength(1);
  });

  it('leaves both sides empty on a phone with one plain camera', async () => {
    compact = true;
    cameras = [FRONT];
    await openCamera();
    expect(button('Switch camera')).toBeUndefined();
    expect(el.querySelectorAll('.sf-camera__spacer')).toHaveLength(2);
  });

  it('lists the cameras on a laptop only when there are several', async () => {
    await openCamera();
    expect(el.querySelector('.sf-camera__select')).toBeNull();
    cameras = [LAPTOP, DESK];
    devices.dispatchEvent(new Event('devicechange'));
    await settle();
    const select = el.querySelector('.sf-camera__select')!;
    expect([...select.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['Laptop camera', 'Desk camera']);
    select.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'desk' } }));
    await settle();
    expect(running().map((t) => t.camera)).toEqual([DESK]);
  });

  it('turns the camera off with the photo, and Retake turns it on again', async () => {
    await openCamera();
    await press('Take photo');
    expect(running()).toHaveLength(0);
    await press('Retake');
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:photo');
    expect(running()).toHaveLength(1);
    expect(add).not.toHaveBeenCalled();
  });

  it('puts the photo with the files of the message', async () => {
    await openCamera();
    await press('Take photo');
    await press('Use photo');
    expect(add).toHaveBeenCalledOnce();
    const [channel, [file]] = add.mock.calls[0]!;
    expect(channel).toBe('general');
    expect(file!.type).toBe('image/jpeg');
    expect(file!.name).toMatch(/^photo-\d{8}-\d{6}\.jpg$/);
    expect(HTMLCanvasElement.prototype.toBlob).toHaveBeenCalledWith(expect.any(Function), 'image/jpeg', 0.92);
    expect(dialog()).toBeNull();
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:photo');
    expect(photoName(new Date(2027, 0, 2, 3, 4, 5))).toBe('photo-20270102-030405.jpg');
  });

  it('turns the camera off on close and on unmount, also when it starts only afterwards', async () => {
    await openCamera();
    dialog()!.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    await settle();
    expect(dialog()).toBeNull();
    expect(running()).toHaveLength(0);

    await choose('camera');
    expect(running()).toHaveLength(1);
    dispose!();
    expect(running()).toHaveLength(0);

    el.remove();
    await setup();
    let answer!: () => void;
    gate = new Promise((r) => (answer = r));
    await choose('camera');
    dispose!();
    answer();
    await settle();
    expect(tracks).toHaveLength(3);
    expect(running()).toHaveLength(0);
  });

  it('turns the camera off in the background and on again after', async () => {
    await openCamera();
    await hide('hidden');
    expect(running()).toHaveLength(0);
    await hide('visible');
    expect(running()).toHaveLength(1);
    await firstFrame();
    await press('Take photo');
    await hide('hidden');
    await hide('visible');
    expect(running()).toHaveLength(0);
  });

  it('says so when the camera is taken away', async () => {
    await openCamera();
    running()[0]!.dispatchEvent(new Event('ended'));
    await settle();
    expect(text()).toContain('The camera could not be started. Try again or choose a file.');
  });
});

describe('camera that does not start', () => {
  const messages: [string, string, () => void][] = [
    ['NotAllowedError', 'Allow camera access in your browser, then try again.', () => {}],
    [
      'NotAllowedError',
      'Allow camera access for WorkFort in your phone settings, then try again.',
      () => {
        (window as any).WorkFortAndroid = {};
      },
    ],
    [
      'NotAllowedError',
      'Allow camera access for WorkFort in your system settings, then try again.',
      () => {
        window.__WORKFORT_MEDIA__ = {} as never;
      },
    ],
    ['NotFoundError', 'No camera was found on this device.', () => {}],
    ['DevicesNotFoundError', 'No camera was found on this device.', () => {}],
    ['NotReadableError', 'The camera could not be started. Try again or choose a file.', () => {}],
  ];
  it.each(messages)('%s: %s', async (name, message, host) => {
    host();
    failure = named(name);
    await openCamera();
    expect(el.querySelector('.sf-camera__error-title')!.textContent).toBe("Chat can't use the camera");
    expect(el.querySelector('.sf-camera__error-text')!.textContent).toBe(message);
  });

  it('tries again', async () => {
    failure = named('NotAllowedError');
    await openCamera();
    failure = undefined;
    await press('Try again');
    expect(text()).toBe('');
    expect(running()).toHaveLength(1);
  });

  it('offers the file picker instead', async () => {
    failure = named('NotAllowedError');
    await openCamera();
    await press('Choose a file');
    expect(dialog()).toBeNull();
    expect(browse).toHaveBeenCalledOnce();
  });
});
