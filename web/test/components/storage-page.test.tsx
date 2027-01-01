// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type AttachmentStoragePage, type Channel, type ChannelAttachmentStorage, type DM } from '@workfort/sharkfin-client';
import { flushPromises } from '../helpers';

const api = vi.hoisted(() => ({
  attachmentStorage: vi.fn(),
  previewAttachmentPrune: vi.fn(),
  pruneAttachments: vi.fn(),
  attachmentRetention: vi.fn(),
  setAttachmentRetention: vi.fn(),
}));
vi.mock('../../src/client', () => ({ getClient: () => api }));

import { StoragePage } from '../../src/components/storage-page';
import { retentionLabel } from '../../src/lib/storage';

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
    effectiveRetention: { mode: 'disabled', source: 'fort' },
    ...over,
  };
}
/** A page whose totals are those of its rows, which share no files. */
function page(channels: ChannelAttachmentStorage[], over: Partial<AttachmentStoragePage> = {}): AttachmentStoragePage {
  const kinds = new Map<string, AttachmentStoragePage['totalMediaKinds'][number]>();
  for (const k of channels.flatMap((c) => c.mediaKinds)) {
    const sum = kinds.get(k.mediaKind) ?? { mediaKind: k.mediaKind, attachmentCount: 0, liveBytes: 0 };
    kinds.set(k.mediaKind, { ...sum, attachmentCount: sum.attachmentCount + k.attachmentCount, liveBytes: sum.liveBytes + k.liveBytes });
  }
  return {
    channels,
    totalAttachmentCount: channels.reduce((n, c) => n + c.attachmentCount, 0),
    totalLiveBytes: channels.reduce((n, c) => n + c.liveBytes, 0),
    totalMediaKinds: [...kinds.values()],
    canPruneFort: false,
    fortEffectiveRetention: { mode: 'disabled', source: 'fort' },
    ...over,
  };
}
const kindsOf = (video: number, image: number) =>
  ({
    attachmentCount: 3,
    liveBytes: video + image,
    mediaKinds: [
      { mediaKind: 'image', attachmentCount: 1, liveBytes: image },
      { mediaKind: 'video', attachmentCount: 2, liveBytes: video },
    ],
  }) satisfies Partial<ChannelAttachmentStorage>;
const preview = (over = {}) => ({
  scope: { kind: 'channel', channelUuid: 'u-dev' },
  filter: {},
  matchingCount: 48,
  excludedCount: 0,
  limited: false,
  estimatedReclaimableBytes: 2_100_000_000,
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
  onSelectChannel.mockReset();
  api.attachmentStorage.mockResolvedValue(page([row('dev')]));
  api.previewAttachmentPrune.mockResolvedValue(preview());
  api.attachmentRetention.mockRejectedValue(refusal('PERMISSION_DENIED', 403));
});
afterEach(() => {
  vi.useRealTimers();
  dispose?.();
  dispose = undefined;
  el?.remove();
});

async function settle() {
  for (let i = 0; i < 4; i++) await flushPromises();
}
/** Past the wait before files are counted. */
async function counted() {
  await new Promise((r) => setTimeout(r, 320));
  await settle();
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
const buttons = (inside: ParentNode = el) => [...inside.querySelectorAll<HTMLElement>('void-button')];
function button(text: string, inside: ParentNode = el): HTMLElement {
  const found = buttons(inside).find((b) => b.textContent?.trim() === text || b.getAttribute('aria-label') === text);
  expect(found, text).toBeTruthy();
  return found!;
}
async function click(target: HTMLElement) {
  target.dispatchEvent(new CustomEvent('void-click'));
  await settle();
}
async function fire(target: Element, type: string, value: unknown) {
  target.dispatchEvent(new CustomEvent(type, { detail: { value } }));
  await settle();
}
const header = () => el.querySelector<HTMLElement>('.sf-main__header')!;
const summary = () => el.querySelector<HTMLElement>('[data-part="summary"]')!;
const rows = () => [...el.querySelectorAll<HTMLElement>('.sf-storage__row')];
const names = () => rows().map((r) => r.querySelector('a')!.textContent);
const cell = (r: HTMLElement, name: string) => r.querySelector(`.sf-storage__${name}`)!.textContent;
const type = (label: string) => [...summary().querySelectorAll<HTMLButtonElement>('.sf-storage__kind')].find((b) => b.textContent!.includes(label))!;
const dialog = (title: string) =>
  [...el.querySelectorAll<HTMLElement>('void-dialog')].find((d) => d.querySelector('void-dialog-title')!.textContent!.startsWith(title))!;
const prune = () => dialog('Clean up files');
const keep = () => dialog('Keep files in');
const field = (label: string) => prune().querySelector(`void-field[label="${label}"]`)!.firstElementChild!;
/** Opens the three dots of a row and returns what they offer. */
async function menu(r: HTMLElement): Promise<HTMLElement[]> {
  r.querySelector('void-popover')!.dispatchEvent(new CustomEvent('void-open'));
  await settle();
  return [...r.querySelectorAll<HTMLElement>('void-menu-item')];
}
async function choose(r: HTMLElement, value: string) {
  await menu(r);
  await fire(r.querySelector('void-menu')!, 'void-select', value);
}

describe('StoragePage list', () => {
  it('shows the totals of the server, and every type with its size and color', async () => {
    api.attachmentStorage.mockResolvedValue(
      page([row('dev', kindsOf(3_000_000, 1_000_000)), row('ops', kindsOf(1_000_000, 1_000_000))], { totalAttachmentCount: 5, totalLiveBytes: 5_500_000 }),
    );
    await mount();
    expect(header().textContent).toContain('Storage');
    expect(cell(summary(), 'total')).toBe('5.5 MB5 files');
    expect([...summary().querySelectorAll('.sf-storage__kind')].map((k) => k.textContent)).toEqual(['Videos 4 MB', 'Images 2 MB']);
    const parts = [...summary().querySelectorAll<HTMLElement>('.sf-storage__part')];
    expect(parts.map((p) => p.className)).toEqual([
      'sf-storage__part sf-storage__color--video',
      'sf-storage__part sf-storage__color--image',
    ]);
    expect(parts.map((p) => Math.round(Number(p.style.flexGrow)))).toEqual([67, 33]);
    expect(summary().querySelector('.sf-storage__dot')!.className).toContain('sf-storage__color--video');
  });

  it('reads every page, largest first, with names, bars and keep times', async () => {
    api.attachmentStorage
      .mockResolvedValueOnce(page([row('dev', kindsOf(3_000_000, 1_000_000)), row('bob', { channelType: 'dm' })], { nextPageToken: 'n' }))
      .mockResolvedValueOnce(
        page([row('bob', { channelType: 'dm' }), row('ops', { liveBytes: 1_000_000, effectiveRetention: { mode: 'ttl', ttlSeconds: 30 * 86_400, source: 'channel' } })]),
      );
    await mount([{ name: 'dev', uuid: 'u-dev', displayName: 'Development' }], [{ channel: 'dm-1', participant: 'bob', participants: ['bob'] }]);
    expect(api.attachmentStorage.mock.calls).toEqual([[{ pageSize: 200 }], [{ pageSize: 200, pageToken: 'n' }]]);
    expect(names()).toEqual(['Development', 'bob', 'ops']);
    expect(rows().map((r) => r.querySelector<HTMLElement>('.sf-storage__bar')!.style.width)).toEqual(['100%', '75%', '25%']);
    expect(rows().map((r) => cell(r, 'time'))).toEqual(['ForeverKeep forever', 'ForeverKeep forever', '30 daysKeep 30 days']);
    expect(cell(rows()[0]!, 'bytes')).toBe('4 MB');
    expect(cell(rows()[0]!, 'files')).toBe('33 files');
    // The server names a DM by the other person; what opens it is its channel.
    rows()[1]!.querySelector('a')!.click();
    expect(onSelectChannel).toHaveBeenCalledWith('dm-1');
  });

  it('starts again when the list moved on between pages', async () => {
    api.attachmentStorage
      .mockResolvedValueOnce(page([row('old')], { nextPageToken: 'n' }))
      .mockRejectedValueOnce(refusal('INVALID_REQUEST', 400))
      .mockResolvedValueOnce(page([row('new')]));
    await mount();
    expect(names()).toEqual(['new']);
  });

  it('shows one type in the list, and all types in the summary', async () => {
    api.attachmentStorage.mockResolvedValue(page([row('dev', kindsOf(3_000_000, 1_000_000)), row('pics', kindsOf(0, 2_000_000)), row('clips')]));
    await mount();
    const before = summary().querySelector('.sf-storage__bar')!.outerHTML;
    type('Images').click();
    await settle();
    expect(type('Images').getAttribute('aria-pressed')).toBe('true');
    expect(names()).toEqual(['pics', 'dev']);
    expect(rows().map((r) => cell(r, 'bytes'))).toEqual(['2 MB', '1 MB']);
    expect(rows()[1]!.querySelectorAll('.sf-storage__part')).toHaveLength(1);
    expect(rows()[1]!.querySelector<HTMLElement>('.sf-storage__bar')!.style.width).toBe('50%');
    expect(summary().querySelector('.sf-storage__bar')!.outerHTML).toBe(before);
    type('Images').click();
    await settle();
    expect(type('Images').getAttribute('aria-pressed')).toBe('false');
    expect(rows()).toHaveLength(3);
  });

  it('searches thousands of channels by name without drawing them all', async () => {
    api.attachmentStorage.mockResolvedValue(page(Array.from({ length: 3000 }, (_, i) => row(`room-${i}`))));
    await mount();
    expect(rows()).toHaveLength(100);
    await click(button('Show more'));
    expect(rows()).toHaveLength(200);
    await fire(el.querySelector('void-input[aria-label="Search"]')!, 'void-input', '#ROOM-299');
    expect(names()).toHaveLength(11);
    await fire(el.querySelector('void-input[aria-label="Search"]')!, 'void-input', 'nowhere');
    expect(rows()).toHaveLength(0);
    expect(el.textContent).toContain('No channels match this filter.');
  });

  it('says when there is nothing, and when it failed', async () => {
    api.attachmentStorage.mockResolvedValue(page([], { canPruneFort: true }));
    api.attachmentRetention.mockResolvedValueOnce(FORT_OFF);
    await mount();
    expect(el.textContent).toContain('No stored files yet.');
    expect(buttons(header())).toHaveLength(0);
    expect(el.querySelector('void-input[aria-label="Search"]')).toBeNull();
    expect(button('Change…', summary())).toBeTruthy();
    expect(el.textContent).not.toContain('No channels match this filter.');
    dispose!();
    api.attachmentStorage.mockRejectedValueOnce(new TypeError('network'));
    await mount();
    expect(el.textContent).not.toContain('No stored files yet.');
    api.attachmentStorage.mockResolvedValue(page([row('dev')]));
    await click(button('Try again'));
    expect(names()).toEqual(['dev']);
  });

  it('offers nothing to those who may not clean up or keep, but shows keep times', async () => {
    api.attachmentStorage.mockResolvedValue(
      page([row('dev', { canPrune: false })], { fortEffectiveRetention: { mode: 'ttl', ttlSeconds: 365 * 86_400, source: 'fort' } }),
    );
    await mount();
    expect(buttons(header())).toHaveLength(0);
    expect(buttons(summary())).toHaveLength(0);
    expect(summary().textContent).toContain('Keep files 1 year');
    expect(rows()[0]!.querySelector('void-popover')).toBeNull();
    expect(cell(rows()[0]!, 'time')).toContain('Forever');
  });

  it('offers in each menu only what one may do there', async () => {
    api.attachmentStorage.mockResolvedValue(page([row('a'), row('b', { canPrune: false })]));
    await mount();
    expect((await menu(rows()[0]!)).map((i) => i.textContent)).toEqual(['Clean up…']);
    expect(rows()[1]!.querySelector('void-popover')).toBeNull();
    dispose!();
    api.attachmentRetention.mockResolvedValue(FORT_OFF);
    await mount();
    expect((await menu(rows()[0]!)).map((i) => i.textContent)).toEqual(['Clean up…', 'Keep files for…']);
    expect((await menu(rows()[1]!)).map((i) => i.textContent)).toEqual(['Keep files for…']);
  });
});

describe('StoragePage cleanup', () => {
  it('starts with all channels for those who may, else with the first', async () => {
    api.attachmentStorage.mockResolvedValue(page([row('dev'), row('ops', { canPrune: false })], { canPruneFort: true }));
    await mount();
    await click(button('Clean up…', header()));
    await counted();
    expect(api.previewAttachmentPrune.mock.calls[0]![0]).toEqual({ kind: 'fort' });
    expect([...prune().querySelectorAll('void-combobox void-option')].map((o) => o.textContent)).toEqual(['All channels', '#dev']);
    dispose!();
    api.attachmentStorage.mockResolvedValue(page([row('ops', { canPrune: false }), row('dev')]));
    await mount();
    await click(button('Clean up…', header()));
    await counted();
    expect(api.previewAttachmentPrune.mock.lastCall![0]).toEqual({ kind: 'channel', channelUuid: 'u-dev' });
    expect([...prune().querySelectorAll('void-combobox void-option')].map((o) => o.textContent)).toEqual(['#dev']);
  });

  it('counts by itself, and removes what it counted last', async () => {
    await mount();
    expect(prune().hasAttribute('open')).toBe(false);
    await choose(rows()[0]!, 'clean');
    await counted();
    expect(prune().hasAttribute('open')).toBe(true);
    expect(api.previewAttachmentPrune).toHaveBeenCalledExactlyOnceWith(
      { kind: 'channel', channelUuid: 'u-dev' },
      { olderThan: expect.stringMatching(/^\d{4}-.*Z$/) },
    );
    expect(prune().textContent).toContain('48 files, 2.1 GB');
    expect(prune().textContent).toContain("The messages stay. The files can't be brought back.");
    expect(prune().querySelector('void-checkbox')).toBeNull();

    // Several changes at once are counted once.
    api.previewAttachmentPrune.mockResolvedValue(preview({ matchingCount: 1, estimatedReclaimableBytes: undefined, previewToken: 'tok2', excludedCount: 2, limited: true }));
    await fire(field('File types'), 'void-change', ['video', 'archive']);
    await fire(field('Older than'), 'void-input', null);
    await fire(field('Larger than'), 'void-input', 10);
    expect(prune().textContent).toContain('Checking…');
    expect(button('Remove files', prune()).hasAttribute('disabled')).toBe(true);
    await counted();
    expect(api.previewAttachmentPrune).toHaveBeenCalledTimes(2);
    expect(api.previewAttachmentPrune.mock.lastCall![1]).toEqual({ minSizeBytes: 10_000_000, mediaKinds: ['video', 'archive'] });
    expect(prune().querySelector('.sf-storage__count strong')!.textContent).toBe('1 file');
    expect(prune().textContent).toContain('Pinned, held, or shared files stay.');
    expect(prune().textContent).toContain('Only the oldest matching files are included in this run.');

    api.pruneAttachments.mockResolvedValue({ removedCount: 1 });
    await click(button('Remove 1 file', prune()));
    expect(api.pruneAttachments).toHaveBeenCalledExactlyOnceWith('tok2', expect.stringMatching(/^[0-9a-f]{32}$/));
    expect(onRemoved).toHaveBeenCalledOnce();
    expect(prune().hasAttribute('open')).toBe(false);
    expect(api.attachmentStorage).toHaveBeenCalledTimes(2);
  });

  it('drops the count of an earlier form that is still on its way', async () => {
    await mount();
    let answer!: (p: unknown) => void;
    api.previewAttachmentPrune.mockReturnValueOnce(new Promise((r) => (answer = r)));
    await choose(rows()[0]!, 'clean');
    await counted();
    await fire(field('Larger than'), 'void-input', 7);
    answer(preview({ matchingCount: 999 }));
    await settle();
    expect(prune().textContent).toContain('Checking…');
    await counted();
    expect(prune().textContent).toContain('48 files');
  });

  it('removes nothing when nothing matches or the form is wrong', async () => {
    api.previewAttachmentPrune.mockResolvedValue(preview({ matchingCount: 0, previewToken: undefined, estimatedReclaimableBytes: 0 }));
    await mount();
    await choose(rows()[0]!, 'clean');
    await counted();
    expect(prune().textContent).toContain('No files match these filters.');
    const remove = button('Remove 0 files', prune());
    expect(remove.hasAttribute('disabled')).toBe(true);
    await click(remove);
    await fire(field('Older than'), 'void-input', -1);
    await counted();
    expect(api.previewAttachmentPrune).toHaveBeenCalledOnce();
    expect(prune().querySelector('void-field[label="Older than"]')!.getAttribute('error')).toBe('Enter a number of days.');
    expect(api.pruneAttachments).not.toHaveBeenCalled();
  });

  it('retries with the same key when no answer came', async () => {
    await mount();
    await choose(rows()[0]!, 'clean');
    await counted();
    api.pruneAttachments.mockRejectedValueOnce(new TypeError('network')).mockResolvedValueOnce({ removedCount: 48 });
    await click(button('Remove 48 files', prune()));
    expect(prune().hasAttribute('open')).toBe(true);
    await click(button('Remove 48 files', prune()));
    const [first, second] = api.pruneAttachments.mock.calls;
    expect(second).toEqual(first);
    expect(prune().hasAttribute('open')).toBe(false);
  });

  it('counts again when the files have changed, and says so', async () => {
    await mount();
    await choose(rows()[0]!, 'clean');
    await counted();
    api.pruneAttachments.mockRejectedValue(refusal('PREVIEW_STALE'));
    api.previewAttachmentPrune.mockResolvedValue(preview({ matchingCount: 47, previewToken: 'tok2' }));
    await click(button('Remove 48 files', prune()));
    await counted();
    expect(prune().textContent).toContain('The files have changed. Check the number and try again.');
    expect(button('Remove 47 files', prune()).hasAttribute('disabled')).toBe(false);
    expect(onRemoved).not.toHaveBeenCalled();
  });
});

describe('StoragePage keep times', () => {
  const channelPolicy = {
    policy: { mode: 'disabled', revision: 4 },
    effective: { mode: 'disabled', source: 'channel' },
    fortPolicy: { mode: 'ttl', ttlSeconds: 86_400, revision: 7 },
  };
  const group = () => keep().querySelector<HTMLElement & { value: string }>('void-radio-group')!;
  const choices = () => [...keep().querySelectorAll('void-radio')].map((r) => r.textContent!.trim());

  it('saves the time for all of Chat in days', async () => {
    api.attachmentRetention.mockResolvedValue(FORT_OFF);
    await mount();
    await click(button('Change…', summary()));
    expect(keep().hasAttribute('open')).toBe(true);
    expect(keep().querySelector('void-dialog-title')!.textContent).toBe('Keep files in all of Chat');
    expect(choices()).toEqual(['Forever', 'Remove after']);
    expect(button('Save', keep()).hasAttribute('disabled')).toBe(true);
    // Typing days chooses them.
    await fire(keep().querySelector('void-number-input')!, 'void-input', 30);
    api.setAttachmentRetention.mockResolvedValue(FORT_OFF);
    await click(button('Save', keep()));
    expect(api.setAttachmentRetention).toHaveBeenCalledWith({ kind: 'fort' }, { mode: 'ttl', ttlSeconds: 2_592_000, expectedRevision: 0 });
    expect(keep().hasAttribute('open')).toBe(false);
    expect(api.attachmentStorage).toHaveBeenCalledTimes(2);
  });

  it('sends both revisions to follow all of Chat, and shows the current time after a conflict', async () => {
    api.attachmentRetention.mockResolvedValueOnce(FORT_OFF).mockResolvedValueOnce(channelPolicy);
    await mount();
    await choose(rows()[0]!, 'keep');
    expect(api.attachmentRetention).toHaveBeenLastCalledWith({ kind: 'channel', channelUuid: 'u-dev' });
    expect(keep().querySelector('void-dialog-title')!.textContent).toBe('Keep files in #dev');
    expect(choices()).toEqual(['Same as all of Chat 1 day', 'Forever', 'Remove after']);
    await fire(group(), 'void-change', 'inherit');
    api.setAttachmentRetention.mockRejectedValue(refusal('REVISION_CONFLICT'));
    api.attachmentRetention.mockResolvedValueOnce({ ...channelPolicy, fortPolicy: { mode: 'disabled', revision: 8 } });
    await click(button('Save', keep()));
    expect(api.setAttachmentRetention).toHaveBeenCalledWith(
      { kind: 'channel', channelUuid: 'u-dev' },
      { mode: 'inherit', expectedRevision: 4, expectedFortRevision: 7 },
    );
    expect(keep().hasAttribute('open')).toBe(true);
    expect(keep().textContent).toContain('The policy changed elsewhere. Reload and try again.');
    expect(choices()[0]).toBe('Same as all of Chat Forever');
  });

  it('never saves a time the server refuses, or a mode it does not know', async () => {
    api.attachmentRetention.mockResolvedValue({ policy: { mode: 'unspecified', revision: 2 }, effective: { mode: 'unspecified', source: 'fort' } });
    await mount();
    await click(button('Change…', summary()));
    expect(button('Save', keep()).hasAttribute('disabled')).toBe(true);
    await fire(keep().querySelector('void-number-input')!, 'void-input', 0);
    expect(keep().textContent).toContain('Enter a number of days.');
    expect(button('Save', keep()).hasAttribute('disabled')).toBe(true);
  });
});

describe('retentionLabel', () => {
  it.each([
    [{ mode: 'disabled' }, 'Forever'],
    [{ mode: 'ttl', ttlSeconds: 86_400 }, '1 day'],
    [{ mode: 'ttl', ttlSeconds: 30 * 86_400 }, '30 days'],
    [{ mode: 'ttl', ttlSeconds: 365 * 86_400 }, '1 year'],
    [{ mode: 'ttl', ttlSeconds: 730 * 86_400 }, '2 years'],
    [{ mode: 'ttl', ttlSeconds: 43_200 }, '0.5 days'],
    [{ mode: 'unspecified' }, 'Unknown'],
  ] as const)('%o is %s', (policy, text) => {
    expect(retentionLabel(policy)).toBe(text);
  });
});
