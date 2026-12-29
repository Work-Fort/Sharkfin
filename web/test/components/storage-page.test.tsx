// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type Channel, type ChannelAttachmentStorage, type DM } from '@workfort/sharkfin-client';
import { flushPromises } from '../helpers';

const api = vi.hoisted(() => ({
  attachmentStorage: vi.fn(),
  storageUsage: vi.fn(),
  previewAttachmentPrune: vi.fn(),
  pruneAttachments: vi.fn(),
  attachmentRetention: vi.fn(),
  setAttachmentRetention: vi.fn(),
}));
vi.mock('../../src/client', () => ({ getClient: () => api }));

import { StoragePage } from '../../src/components/storage-page';

const refusal = (code: string, status = 409) =>
  new SharkfinError(`HTTP ${status}`, status, undefined, { code: `ATTACHMENT_STORAGE_ERROR_CODE_${code}`, message: 'm' });

function row(name: string, over: Partial<ChannelAttachmentStorage> = {}): ChannelAttachmentStorage {
  return {
    channelUuid: `u-${name}`,
    channel: name,
    channelType: 'channel',
    attachmentCount: 2,
    liveBytes: 3_000_000,
    mediaKinds: [{ mediaKind: 'video', attachmentCount: 2, liveBytes: 3_000_000 }],
    canPrune: true,
    ...over,
  };
}
const preview = (over = {}) => ({
  scope: { kind: 'channel', channelUuid: 'u-dev' },
  filter: { minSizeBytes: 5_000_000 },
  matchingCount: 3,
  excludedCount: 1,
  limited: false,
  previewToken: 'tok',
  ...over,
});
const FORT_OFF = { policy: { mode: 'disabled', revision: 0 }, effective: { mode: 'disabled', source: 'fort' } };

let dispose: (() => void) | undefined;
let el: HTMLElement;
const onRemoved = vi.fn();
const onSelectChannel = vi.fn();

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset();
  onRemoved.mockReset();
  api.attachmentStorage.mockResolvedValue({ channels: [row('dev')] });
  api.storageUsage.mockResolvedValue({ incomplete: false, visibleLiveBytes: 3_000_000, buckets: [] });
  api.attachmentRetention.mockRejectedValue(refusal('PERMISSION_DENIED', 403));
});
afterEach(() => {
  dispose?.();
  dispose = undefined;
  el?.remove();
});

async function settle() {
  for (let i = 0; i < 4; i++) await flushPromises();
}
async function mount(channels: Partial<Channel>[] = [], dms: Partial<DM>[] = []) {
  el = document.createElement('div');
  document.body.appendChild(el);
  dispose = render(
    () => <StoragePage channels={channels as Channel[]} dms={dms as DM[]} onSelectChannel={onSelectChannel} onRemoved={onRemoved} />,
    el,
  );
  await settle();
}
const part = (name: string) => el.querySelector<HTMLElement>(`[data-part="${name}"]`);
function button(text: string, inside: ParentNode = el): HTMLElement {
  const found = [...inside.querySelectorAll<HTMLElement>('void-button')].find(
    (b) => b.textContent?.trim().startsWith(text) || b.getAttribute('aria-label') === text,
  );
  expect(found, text).toBeTruthy();
  return found!;
}
async function click(target: HTMLElement) {
  target.dispatchEvent(new CustomEvent('void-click'));
  await settle();
}
async function fire(target: Element, type: string, value: string) {
  target.dispatchEvent(new CustomEvent(type, { detail: { value } }));
  await settle();
}
const input = (label: string, inside: ParentNode = el) => inside.querySelector(`void-input[aria-label="${label}"]`)!;
const select = (label: string, inside: ParentNode = el) => inside.querySelector(`void-select[aria-label="${label}"]`)!;
const dialog = (name: string) => part(name)!.querySelector<HTMLElement>('void-dialog')!;
/** Confirms in the dialog of a card. */
const confirm = (name: string) => click(dialog(name).querySelector<HTMLElement>('void-button[color="error"]')!);

async function previewed(over = {}) {
  api.previewAttachmentPrune.mockResolvedValue(preview(over));
  await mount();
  await click(button('Clean up #dev'));
  await click(button('Preview', part('prune')!));
}

describe('StoragePage breakdown', () => {
  it('lists channels and DMs by name with their kinds, and loads more', async () => {
    api.attachmentStorage
      .mockResolvedValueOnce({ channels: [row('dev'), row('dm-1', { channelType: 'dm' })], nextPageToken: 'n' })
      .mockResolvedValueOnce({ channels: [row('dm-1', { channelType: 'dm' }), row('ops', { canPrune: false })] });
    await mount([{ name: 'dev', uuid: 'u-dev', displayName: 'Development' }], [{ channel: 'dm-1', participant: 'bob', participants: ['bob'] }]);
    const rows = () => [...el.querySelectorAll('.sf-storage__row')].map((r) => r.querySelector('a')!.textContent);
    expect(rows()).toEqual(['#Development', '@bob']);
    expect(el.querySelector('.sf-storage__row')!.textContent).toContain('Videos: 2, 3 MB');
    await click(button('Show more channels'));
    expect(api.attachmentStorage).toHaveBeenLastCalledWith({ pageSize: 50, pageToken: 'n' });
    expect(rows()).toEqual(['#Development', '@bob', '#ops']);
    // Only where the server says so.
    expect(el.querySelector('[aria-label="Clean up #ops"]')).toBeNull();
  });

  it('shows estimates and totals only when the server sent them', async () => {
    await mount();
    expect(el.querySelector('void-stat[label="Whole server"]')).toBeNull();
    expect(el.textContent).not.toContain('could be freed');
    dispose!();
    api.storageUsage.mockResolvedValue({
      incomplete: true,
      visibleLiveBytes: 1,
      fortTotals: { liveBytes: 9_000_000, estimatedReclaimableBytes: 0 },
      buckets: [{ kind: 'channel', id: 'u-dev', name: 'dev', estimatedReclaimableBytes: 0 }],
    });
    await mount();
    expect(el.querySelector('void-stat[label="Whole server"]')!.getAttribute('value')).toBe('9 MB');
    expect(el.querySelector('void-stat[label="Waiting to be deleted"]')).toBeNull();
    expect(el.textContent).toContain('about 0 B could be freed');
    expect(el.textContent).toContain("haven't been measured");
  });

  it('offers neither cleanup nor retention to those who may not', async () => {
    api.attachmentStorage.mockResolvedValue({ channels: [row('dev', { canPrune: false })] });
    await mount();
    expect(part('prune')).toBeNull();
    expect(part('retention')).toBeNull();
  });

  it('finds one of thousands of channels without drawing them all', async () => {
    await mount(Array.from({ length: 3000 }, (_, i) => ({ name: `room-${i}`, uuid: `u-${i}` })));
    await fire(input('Show one channel'), 'void-input', '#room-29');
    const items = [...part('breakdown')!.querySelectorAll<HTMLElement>('void-list-item')];
    expect(items).toHaveLength(8);
    expect(part('breakdown')!.textContent).toContain('103 more match');
    await click(items[0]!);
    expect(api.attachmentStorage).toHaveBeenLastCalledWith({ pageSize: 50, channelUuid: 'u-29' });
  });
});

describe('StoragePage cleanup', () => {
  it('previews first, and removes only after a confirmation', async () => {
    await previewed();
    expect(api.previewAttachmentPrune).toHaveBeenCalledWith(
      { kind: 'channel', channelUuid: 'u-dev' },
      { olderThan: expect.stringMatching(/^\d{4}-.*Z$/) },
    );
    const text = part('prune')!.textContent!;
    expect(text).toContain('3 attachments would be removed');
    // The filter as the server answered it, not as the form has it.
    expect(text).toContain('5 MB or larger');
    expect(text).toContain('1 attachment that match but stay');
    expect(text).toContain('[attachment removed]');
    expect(text).not.toContain('Could free');

    await click(button('Remove 3 attachments…', part('prune')!));
    expect(api.pruneAttachments).not.toHaveBeenCalled();
    api.pruneAttachments.mockResolvedValue({ removedCount: 3 });
    await confirm('prune');
    expect(api.pruneAttachments).toHaveBeenCalledWith('tok', expect.stringMatching(/^[0-9a-f]{32}$/));
    expect(onRemoved).toHaveBeenCalledOnce();
    expect(part('prune')!.textContent).toContain('Removed 3 attachments.');
    expect(api.attachmentStorage).toHaveBeenCalledTimes(2);
  });

  it('retries with the same key when no answer came', async () => {
    await previewed();
    await click(button('Remove 3 attachments…', part('prune')!));
    api.pruneAttachments.mockRejectedValueOnce(new TypeError('network')).mockResolvedValueOnce({ removedCount: 3 });
    await confirm('prune');
    expect(dialog('prune').textContent).toContain('nothing is removed twice');
    await confirm('prune');
    const [first, second] = api.pruneAttachments.mock.calls;
    expect(second).toEqual(first);
  });

  it('drops a stale preview and says nothing was removed', async () => {
    await previewed();
    await click(button('Remove 3 attachments…', part('prune')!));
    api.pruneAttachments.mockRejectedValue(refusal('PREVIEW_STALE'));
    await confirm('prune');
    expect(part('prune')!.querySelector('[aria-label="Preview"]')).toBeNull();
    expect(part('prune')!.textContent).toContain('Nothing was removed');
    expect(onRemoved).not.toHaveBeenCalled();
  });

  it('forgets the preview when the form changes, also one still on its way', async () => {
    await previewed();
    expect(part('prune')!.querySelector('[aria-label="Preview"]')).toBeTruthy();
    await fire(select('Age'), 'void-change', '');
    expect(part('prune')!.querySelector('[aria-label="Preview"]')).toBeNull();

    let answer!: (p: unknown) => void;
    api.previewAttachmentPrune.mockReturnValue(new Promise((r) => (answer = r)));
    await click(button('Preview', part('prune')!));
    await fire(input('Smallest size (MB)'), 'void-input', '7');
    answer(preview());
    await settle();
    expect(part('prune')!.querySelector('[aria-label="Preview"]')).toBeNull();
  });

  it('never previews without a channel, and says when nothing matches', async () => {
    await mount();
    expect(button('Preview', part('prune')!).hasAttribute('disabled')).toBe(true);
    dispose!();
    await previewed({ matchingCount: 0, excludedCount: 0, previewToken: undefined });
    expect(part('prune')!.textContent).toContain('Nothing would be removed');
    expect([...part('prune')!.querySelectorAll('void-button')].some((b) => /^Remove/.test(b.textContent!.trim()) && !b.closest('void-dialog'))).toBe(false);
  });

  it('takes the whole server away from those who may only clean up channels', async () => {
    await mount();
    await fire(part('prune')!.querySelector('void-segmented-control')!, 'void-change', 'fort');
    api.previewAttachmentPrune.mockRejectedValue(refusal('PERMISSION_DENIED', 403));
    await click(button('Preview', part('prune')!));
    expect(api.previewAttachmentPrune.mock.calls[0]![0]).toEqual({ kind: 'fort' });
    expect(part('prune')!.querySelector('void-segmented-control')).toBeNull();
    expect(part('prune')!.textContent).toContain('not the whole server');
  });
});

describe('StoragePage retention', () => {
  const channelPolicy = {
    policy: { mode: 'disabled', revision: 4 },
    effective: { mode: 'disabled', source: 'channel' },
    fortPolicy: { mode: 'ttl', ttlSeconds: 86_400, revision: 7 },
  };
  const retention = () => part('retention')!;

  it('warns about unreadable channels before the server gets a TTL', async () => {
    api.attachmentRetention.mockResolvedValue(FORT_OFF);
    await mount();
    expect(retention().textContent).toContain('Nothing is removed automatically.');
    expect(button('Save policy', retention()).hasAttribute('disabled')).toBe(true);
    await fire(select('Policy'), 'void-change', 'ttl');
    expect(retention().textContent).toContain('direct messages and private channels');
    await click(button('Save policy', retention()));
    expect(api.setAttachmentRetention).not.toHaveBeenCalled();
    api.setAttachmentRetention.mockResolvedValue({
      policy: { mode: 'ttl', ttlSeconds: 7_776_000, revision: 1 },
      effective: { mode: 'ttl', ttlSeconds: 7_776_000, source: 'fort' },
    });
    await confirm('retention');
    expect(api.setAttachmentRetention).toHaveBeenCalledWith({ kind: 'fort' }, { mode: 'ttl', ttlSeconds: 7_776_000, expectedRevision: 0 });
    expect(retention().textContent).toContain('Attachments are removed after 90 days.');
  });

  it('sends both revisions to inherit, and shows the current policy after a conflict', async () => {
    api.attachmentRetention.mockResolvedValueOnce(FORT_OFF).mockResolvedValueOnce(channelPolicy);
    await mount();
    await click(button('Retention of #dev'));
    expect(api.attachmentRetention).toHaveBeenLastCalledWith({ kind: 'channel', channelUuid: 'u-dev' });
    expect(retention().textContent).toContain("Server's policy: Attachments are removed after 1 day.");
    await fire(select('Policy'), 'void-change', 'inherit');
    await click(button('Save policy', retention()));
    api.setAttachmentRetention.mockRejectedValue(refusal('REVISION_CONFLICT'));
    api.attachmentRetention.mockResolvedValueOnce({ ...channelPolicy, fortPolicy: { mode: 'disabled', revision: 8 } });
    await confirm('retention');
    expect(api.setAttachmentRetention).toHaveBeenCalledWith(
      { kind: 'channel', channelUuid: 'u-dev' },
      { mode: 'inherit', expectedRevision: 4, expectedFortRevision: 7 },
    );
    expect(retention().textContent).toContain('Nothing was saved');
    expect(retention().textContent).toContain("Server's policy: Nothing is removed automatically.");
  });

  it('shows an unknown mode as unknown', async () => {
    api.attachmentRetention.mockResolvedValue({
      policy: { mode: 'unspecified', revision: 2 },
      effective: { mode: 'unspecified', source: 'fort' },
    });
    await mount();
    expect(retention().textContent).toContain('Unknown policy');
    expect(retention().textContent).not.toContain('Nothing is removed automatically.');
  });
});
