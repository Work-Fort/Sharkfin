// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type ChannelTeam, type CustomMediaAsset } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: ReturnType<typeof createMockClient> & Record<string, ReturnType<typeof vi.fn>>;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { SettingsDialog } from '../../src/components/settings-dialog';
import { createCustomMediaStore } from '../../src/stores/custom-media';

const asset = (over: Partial<CustomMediaAsset> = {}): CustomMediaAsset => ({
  id: 'cm_1', kind: 'emoji', scope: 'fort', name: 'party', altText: 'Party time', mediaUrl: '/m', animated: false, width: 64, height: 64,
  bytes: 1, retired: false, createdAt: '2026-01-01T00:00:00Z', ...over,
});
const LIMITS = {
  emojiMaxBytes: 262144, emojiMaxDimension: 128, stickerMaxBytes: 2097152, stickerMaxDimension: 512,
  maxFrames: 100, maxTotalPixels: 16000000, maxAssets: 1000,
};

describe('the Emojis tab of the settings', () => {
  let el: HTMLElement;
  let dispose: () => void;
  const onClose = vi.fn();
  const created: string[] = [];
  const revoked: string[] = [];

  beforeEach(() => {
    client = createMockClient() as unknown as typeof client;
    client.listCustomMedia = vi.fn(async () => ({ assets: [asset()] }));
    client.customMediaLimits = vi.fn(async () => LIMITS);
    client.setCustomMediaLimits = vi.fn(async (l) => l);
    client.uploadCustomMedia = vi.fn(async () => asset({ id: 'cm_2', name: 'new' }));
    client.updateCustomMedia = vi.fn(async () => asset());
    client.retireCustomMedia = vi.fn(async () => undefined);
    client.listCustomMediaAudit = vi.fn(async () => ({
      records: [{ asset: asset({ retired: true }), createdBy: 'ada', retiredBy: 'bob', retiredAt: '2026-02-01T00:00:00Z' }],
    }));
    created.length = revoked.length = 0;
    URL.createObjectURL = vi.fn(() => (created.push(`blob:${created.length}`), created.at(-1)!));
    URL.revokeObjectURL = vi.fn((u) => void revoked.push(u));
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')));
  });
  afterEach(() => {
    dispose();
    el.remove();
    vi.unstubAllGlobals();
    onClose.mockClear();
  });

  async function open(perms = ['emoji:use', 'emoji:manage'], canSetLimits = true, teams: ChannelTeam[] = []) {
    el = document.createElement('div');
    document.body.append(el);
    dispose = render(() => {
      const store = createCustomMediaStore(client, (p) => perms.includes(p), () => teams);
      return <SettingsDialog open channels={[]} customMedia={store} canSetLimits={canSetLimits} onClose={onClose} />;
    }, el);
    await flushPromises();
    const tabs = el.querySelector('void-tabs')!;
    tabs.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'emojis' } }));
    await flushPromises();
    await flushPromises();
  }
  const button = (label: string) =>
    [...el.querySelectorAll('void-button')].find((b) => (b.getAttribute('aria-label') ?? b.textContent) === label) as HTMLElement;
  const click = async (label: string) => {
    button(label).dispatchEvent(new CustomEvent('void-click'));
    await flushPromises();
  };
  const fill = (name: string, value: string) =>
    el.querySelector(`void-input[name="${name}"]`)!.dispatchEvent(new CustomEvent('void-input', { detail: { value } }));
  const view = async (value: string) => {
    el.querySelector('[aria-label="Emoji settings"]')!.dispatchEvent(new CustomEvent('void-change', { detail: { value } }));
    await flushPromises();
  };
  const choose = async (name: string) => {
    const files = [new File(['x'], name, { type: 'image/webp' })];
    el.querySelector('void-file-upload')!.dispatchEvent(new CustomEvent('void-change', { detail: { files, value: files } }));
    await flushPromises();
    return files[0];
  };

  it('is only there for those who manage emojis, and the limits for those who also change server settings', async () => {
    await open(['emoji:use']);
    expect(el.querySelector('void-tabs-trigger[value="emojis"]')).toBeNull();
    dispose();
    await open(undefined, false);
    expect([...el.querySelectorAll('[aria-label="Emoji settings"] > *')].map((i) => i.textContent)).toEqual(['Library', 'History']);
  });

  const DESIGN: ChannelTeam = { id: 'tm_1', slug: 'design', name: 'Design Guild' };
  const select = async (label: string, value: string, nth = 0) => {
    el.querySelectorAll(`void-select[aria-label="${label}"]`)[nth]!.dispatchEvent(new CustomEvent('void-change', { detail: { value } }));
    await flushPromises();
  };

  it('lets the members of a team upload for it, and change what they uploaded', async () => {
    const mates = asset({ id: 'cm_3', name: 'mates', scope: 'team', teamId: 'tm_1' });
    const mine = asset({ id: 'cm_4', name: 'mine', scope: 'team', teamId: 'tm_1' });
    client.listCustomMedia = vi.fn(async (o) => ({ assets: o.mine ? [mine] : [mine, mates, asset()] }));
    await open(['emoji:use', 'emoji:upload']);
    expect(el.querySelector('void-tabs-trigger[value="emojis"]')).toBeNull(); // In no team.
    dispose();
    await open(['emoji:use', 'emoji:upload'], true, [DESIGN]);
    expect(el.querySelector('[aria-label="Emoji settings"]')).toBeNull();
    expect(client.customMediaLimits).not.toHaveBeenCalled();
    expect(el.querySelector('void-segmented-control[aria-label="Scope"]')).toBeNull();
    expect(el.querySelector('void-field[label="Team"] void-field-helper')!.textContent).toBe('Only members of this team can see or use it.');
    expect([...el.querySelectorAll('.sf-custom-media__owner')].map((b) => b.textContent)).toEqual(['Design Guild', 'Design Guild', 'Fort']);
    expect([button('Edit mine'), button('Edit mates'), button('Edit party')].map(Boolean)).toEqual([true, false, false]);

    const file = await choose('wave.webp');
    fill('custom_media_alt', 'A wave');
    await flushPromises();
    await click('Upload emoji');
    expect(el.textContent).toContain('Choose a team first.');
    expect(client.uploadCustomMedia).not.toHaveBeenCalled();
    await select('Team', 'tm_1');
    client.uploadCustomMedia.mockRejectedValueOnce(
      new SharkfinError('no', 403, undefined, { code: 'CUSTOM_MEDIA_ERROR_CODE_PERMISSION_DENIED', message: 'x' }),
    );
    await click('Upload emoji');
    expect(el.textContent).toContain('You can only upload to your own teams.');
    await click('Upload emoji');
    expect(client.uploadCustomMedia).toHaveBeenLastCalledWith(file, { kind: 'emoji', name: 'wave', altText: 'A wave', teamId: 'tm_1' });
  });

  it('offers those who manage emojis the fort or a team, and filters the library by either', async () => {
    await open(undefined, true, [DESIGN]);
    const scope = el.querySelector('void-segmented-control[aria-label="Scope"]')!;
    expect([...scope.children].map((i) => i.textContent)).toEqual(['Fort', 'Team']);
    expect(el.querySelector('void-field[label="Team"]')).toBeNull();
    scope.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'team' } }));
    await flushPromises();
    expect(el.querySelector('void-field[label="Team"]')).not.toBeNull();
    const filter = el.querySelector('void-select[aria-label="Scope"]')!;
    expect([...filter.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['All', 'Fort', 'Design Guild']);
    await select('Scope', 'tm_1');
    expect(client.listCustomMedia).toHaveBeenLastCalledWith({ teamId: 'tm_1', limit: 60 });
    await select('Scope', 'fort');
    expect(client.listCustomMedia).toHaveBeenLastCalledWith({ scope: 'fort', limit: 60 });
  });

  it('uploads with a preview, whose address it gives back', async () => {
    await open();
    const file = await choose('Big Wave.webp');
    expect(el.querySelector('.sf-custom-upload__preview')!.getAttribute('src')).toBe('blob:0');
    expect(button('Upload emoji').hasAttribute('disabled')).toBe(true);
    fill('custom_media_alt', 'A wave');
    await flushPromises();
    await click('Upload emoji');
    expect(client.uploadCustomMedia).toHaveBeenCalledWith(file, { kind: 'emoji', name: 'big_wave', altText: 'A wave' });
    expect(el.textContent).toContain('Uploaded :new:.');
    expect(revoked).toEqual(['blob:0']);

    await choose('again.webp');
    dispose();
    expect(revoked).toEqual(created);
  });

  it('says why the server refused an upload, and keeps what was filled in', async () => {
    await open();
    client.uploadCustomMedia!.mockRejectedValueOnce(
      new SharkfinError('taken', 409, undefined, { code: 'CUSTOM_MEDIA_ERROR_CODE_NAME_TAKEN', message: 'x' }),
    );
    await choose('wave.webp');
    fill('custom_media_alt', 'A wave');
    await flushPromises();
    await click('Upload emoji');
    expect(el.querySelector('.sf-custom-upload void-alert')!.textContent).toBe('Another emoji or sticker has this name.');
    expect(el.querySelector('.sf-custom-upload__preview')).toBeTruthy();
  });

  it('sends only what was changed in an edit', async () => {
    await open();
    await click('Edit party');
    fill('edit_alt', 'Confetti');
    await flushPromises();
    await click('Save');
    expect(client.updateCustomMedia).toHaveBeenCalledExactlyOnceWith('cm_1', { altText: 'Confetti' });
  });

  it('retires only after a confirmation, which does not close the settings', async () => {
    await open();
    await click('Retire party');
    expect(client.retireCustomMedia).not.toHaveBeenCalled();
    const dialog = el.querySelector('.sf-custom-retire')!;
    expect(dialog.textContent).toContain("This can't be undone");
    dialog.dispatchEvent(new CustomEvent('void-close', { bubbles: true }));
    expect(onClose).not.toHaveBeenCalled();
    await flushPromises();
    await click('Retire party');
    await click('Retire for good');
    expect(client.retireCustomMedia).toHaveBeenCalledExactlyOnceWith('cm_1');
    client._emit('custom_media.updated', { action: 'retired', asset: asset({ retired: true, mediaUrl: undefined }) });
    expect(el.querySelector('.sf-custom-media__row')).toBeNull();
  });

  it('saves all limits, sizes in bytes', async () => {
    await open();
    await view('limits');
    const field = el.querySelector('void-number-input[name="emojiMaxBytes"]')!;
    expect((field as HTMLElement & { value: unknown }).value ?? field.getAttribute('value')).toEqual(expect.anything());
    field.dispatchEvent(new CustomEvent('void-change', { detail: { value: 512 } }));
    await flushPromises();
    await click('Save limits');
    expect(client.setCustomMediaLimits).toHaveBeenCalledExactlyOnceWith({ ...LIMITS, emojiMaxBytes: 524288 });
    expect(el.textContent).toContain('Saved the limits.');
  });

  it('lists who uploaded and retired what', async () => {
    await open();
    await view('history');
    const row = el.querySelector('.sf-custom-media__row')!;
    expect(row.textContent).toContain('Uploaded by ada');
    expect(row.textContent).toContain('Retired by bob');
  });
});
