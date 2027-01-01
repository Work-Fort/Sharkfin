// Playwright's WebKit has a made-up camera, which puts a menu between the paperclip and the files.
import type { Page } from '@playwright/test';

/** Hides the browser's cameras, so that the paperclip opens the files directly. Call it before the page loads. */
export async function hideCameras(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const devices = navigator.mediaDevices as MediaDevices | undefined;
    if (!devices) return;
    const all = devices.enumerateDevices.bind(devices);
    devices.enumerateDevices = async () => (await all()).filter((d) => d.kind !== 'videoinput');
  });
}
