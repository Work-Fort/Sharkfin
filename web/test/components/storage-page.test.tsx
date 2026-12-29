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
/** Ticks the box of the preview and removes. */
async function confirm() {
  const card = part('prune')!;
  const box = [...card.querySelectorAll('void-checkbox')].find((b) => b.textContent!.includes('I understand these attachments cannot be restored.'))!;
  box.dispatchEvent(new CustomEvent('void-change', { detail: { checked: true } }));
  await settle();
  await click(button('Remove attachments', card));
}
const PREVIEW = '[aria-label="Cleanup preview"]';

async function previewed(over = {}) {
  api.previewAttachmentPrune.mockResolvedValue(preview(over));
  await mount();
  await click(button('Clean up #dev'));
  await click(button('Preview cleanup', part('prune')!));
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
    await click(button('Show more'));
    expect(api.attachmentStorage).toHaveBeenLastCalledWith({ pageSize: 50, pageToken: 'n' });
    expect(rows()).toEqual(['#Development', '@bob', '#ops']);
    // Only where the server says so.
    expect(el.querySelector('[aria-label="Clean up #ops"]')).toBeNull();
  });

  it('shows estimates only when the server sent them', async () => {
    await mount();
    expect(el.textContent).toContain('Live size 3 MB');
    expect(el.textContent).not.toContain('Reclaimable (est.)');
    dispose!();
    api.storageUsage.mockResolvedValue({
      incomplete: true,
      visibleLiveBytes: 1,
      buckets: [{ kind: 'channel', id: 'u-dev', name: 'dev', estimatedReclaimableBytes: 0 }],
    });
    await mount();
    expect(el.textContent).toContain('Reclaimable (est.) 0 B');
    expect(el.textContent).toContain('Some sizes are still being measured.');
  });

  it('says when there is nothing', async () => {
    api.attachmentStorage.mockResolvedValue({ channels: [] });
    await mount();
    expect(part('breakdown')!.textContent).toContain('No stored attachments found.');
  });

  it('offers neither cleanup nor retention to those who may not', async () => {
    api.attachmentStorage.mockResolvedValue({ channels: [row('dev', { canPrune: false })] });
    await mount();
    expect(part('prune')).toBeNull();
    expect(part('retention')).toBeNull();
  });

  it('finds one of thousands of channels without drawing them all', async () => {
    await mount(Array.from({ length: 3000 }, (_, i) => ({ name: `room-${i}`, uuid: `u-${i}` })));
    await fire(input('Channel', part('breakdown')!), 'void-input', '#room-29');
    const items = [...part('breakdown')!.querySelectorAll<HTMLElement>('void-list-item')];
    expect(items).toHaveLength(8);
    expect(part('breakdown')!.textContent).toContain('103 more channels match.');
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
    expect(text).toContain('Attachments to remove3');
    expect(text).toContain('Kept (pinned, held or shared): 1');
    expect(text).toContain('Messages stay in chat with an "[attachment removed]" marker. Free space updates after background cleanup.');
    expect(text).not.toContain('Estimated reclaimable');

    const remove = button('Remove attachments', part('prune')!);
    expect(remove.hasAttribute('disabled')).toBe(true);
    await click(remove);
    expect(api.pruneAttachments).not.toHaveBeenCalled();
    api.pruneAttachments.mockResolvedValue({ removedCount: 3 });
    await confirm();
    expect(api.pruneAttachments).toHaveBeenCalledWith('tok', expect.stringMatching(/^[0-9a-f]{32}$/));
    expect(onRemoved).toHaveBeenCalledOnce();
    expect(part('prune')!.textContent).toContain('Removed 3 attachments. Background cleanup will reclaim space.');
    expect(api.attachmentStorage).toHaveBeenCalledTimes(2);
  });

  it('retries with the same key when no answer came', async () => {
    await previewed();
    api.pruneAttachments.mockRejectedValueOnce(new TypeError('network')).mockResolvedValueOnce({ removedCount: 3 });
    await confirm();
    expect(part('prune')!.querySelector(PREVIEW)).toBeTruthy();
    await click(button('Remove attachments', part('prune')!));
    const [first, second] = api.pruneAttachments.mock.calls;
    expect(second).toEqual(first);
  });

  it('drops a stale preview and says so', async () => {
    await previewed();
    api.pruneAttachments.mockRejectedValue(refusal('PREVIEW_STALE'));
    await confirm();
    expect(part('prune')!.querySelector(PREVIEW)).toBeNull();
    expect(part('prune')!.textContent).toContain('This preview expired or changed. Run a new preview to continue.');
    expect(onRemoved).not.toHaveBeenCalled();
  });

  it('forgets the preview when the form changes, also one still on its way', async () => {
    await previewed();
    expect(part('prune')!.querySelector(PREVIEW)).toBeTruthy();
    await fire(input('Older than (days)'), 'void-input', '');
    expect(part('prune')!.querySelector(PREVIEW)).toBeNull();

    let answer!: (p: unknown) => void;
    api.previewAttachmentPrune.mockReturnValue(new Promise((r) => (answer = r)));
    await click(button('Preview cleanup', part('prune')!));
    await fire(input('Minimum size (MB)'), 'void-input', '7');
    answer(preview());
    await settle();
    expect(part('prune')!.querySelector(PREVIEW)).toBeNull();
  });

  it('never previews without a channel, and says when nothing matches', async () => {
    await mount();
    expect(button('Preview cleanup', part('prune')!).hasAttribute('disabled')).toBe(true);
    dispose!();
    await previewed({ matchingCount: 0, excludedCount: 0, previewToken: undefined });
    expect(part('prune')!.textContent).toContain('No attachments match these filters.');
    expect([...part('prune')!.querySelectorAll('void-button')].some((b) => b.textContent!.trim() === 'Remove attachments')).toBe(false);
  });

  it('cancels the preview, and refuses an age that is no number', async () => {
    await previewed();
    await click(button('Cancel', part('prune')!));
    expect(part('prune')!.querySelector(PREVIEW)).toBeNull();
    await fire(input('Older than (days)'), 'void-input', 'soon');
    expect(button('Preview cleanup', part('prune')!).hasAttribute('disabled')).toBe(true);
  });

  it('takes the wider scope away from those who may only clean up channels', async () => {
    await mount();
    await fire(select('Scope'), 'void-change', 'fort');
    api.previewAttachmentPrune.mockRejectedValue(refusal('PERMISSION_DENIED', 403));
    await click(button('Preview cleanup', part('prune')!));
    expect(api.previewAttachmentPrune.mock.calls[0]![0]).toEqual({ kind: 'fort' });
    expect(select('Scope').querySelector('option[value="fort"]')).toBeNull();
    expect(part('prune')!.textContent).toContain('You can only clean up single channels.');
  });
});

describe('StoragePage retention', () => {
  const channelPolicy = {
    policy: { mode: 'disabled', revision: 4 },
    effective: { mode: 'disabled', source: 'channel' },
    fortPolicy: { mode: 'ttl', ttlSeconds: 86_400, revision: 7 },
  };
  const retention = () => part('retention')!;

  it('says whom the Fort default reaches, and saves it in days', async () => {
    api.attachmentRetention.mockResolvedValue(FORT_OFF);
    await mount();
    expect(retention().textContent).toContain('Applies to every channel and DM that inherits the Fort default.');
    expect(button('Save policy', retention()).hasAttribute('disabled')).toBe(true);
    await fire(select('Mode'), 'void-change', 'ttl');
    expect(input('Keep attachments for (days)').getAttribute('value') ?? (input('Keep attachments for (days)') as HTMLInputElement).value).toBe('90');
    api.setAttachmentRetention.mockResolvedValue({
      policy: { mode: 'ttl', ttlSeconds: 7_776_000, revision: 1 },
      effective: { mode: 'ttl', ttlSeconds: 7_776_000, source: 'fort' },
    });
    await click(button('Save policy', retention()));
    expect(api.setAttachmentRetention).toHaveBeenCalledWith({ kind: 'fort' }, { mode: 'ttl', ttlSeconds: 7_776_000, expectedRevision: 0 });
    expect(retention().textContent).toContain('Retention policy saved.');
  });

  it('sends both revisions to inherit, and shows the current policy after a conflict', async () => {
    api.attachmentRetention.mockResolvedValueOnce(FORT_OFF).mockResolvedValueOnce(channelPolicy);
    await mount();
    await click(button('Retention of #dev'));
    expect(api.attachmentRetention).toHaveBeenLastCalledWith({ kind: 'channel', channelUuid: 'u-dev' });
    expect(retention().textContent).toContain('Fort default: Delete after 1 days');
    await fire(select('Mode'), 'void-change', 'inherit');
    api.setAttachmentRetention.mockRejectedValue(refusal('REVISION_CONFLICT'));
    api.attachmentRetention.mockResolvedValueOnce({ ...channelPolicy, fortPolicy: { mode: 'disabled', revision: 8 } });
    await click(button('Save policy', retention()));
    expect(api.setAttachmentRetention).toHaveBeenCalledWith(
      { kind: 'channel', channelUuid: 'u-dev' },
      { mode: 'inherit', expectedRevision: 4, expectedFortRevision: 7 },
    );
    expect(retention().textContent).toContain('The policy changed elsewhere. Reload and try again.');
    expect(retention().textContent).toContain('Fort default: Off');
  });

  it('shows an unknown mode as unknown', async () => {
    api.attachmentRetention.mockResolvedValue({
      policy: { mode: 'unspecified', revision: 2 },
      effective: { mode: 'unspecified', source: 'fort' },
    });
    await mount();
    expect(retention().textContent).toContain('Unknown');
    expect(button('Save policy', retention()).hasAttribute('disabled')).toBe(true);
  });
});
