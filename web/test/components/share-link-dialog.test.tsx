// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createRoot, flush } from 'solid-js';
import type { Attachment } from '@workfort/sharkfin-client';
import { ShareLinkDialog } from '../../src/components/share-link-dialog';
import { MessageAttachments } from '../../src/components/attachments';
import { createAttachmentShares, type AttachmentShares } from '../../src/stores/attachment-shares';
import { flushPromises } from '../helpers';

const link = (token: string) => ({
  token,
  url: `https://fort.example/s/${token}`,
  createdAt: '2026-12-24T00:00:00Z',
  expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
});
const file = { id: 'att_1', filename: 'app.apk', contentType: 'application/zip', sizeBytes: 3, inline: false, url: '/media/x' } as Attachment;

let cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.forEach((f) => f());
  cleanup = [];
});

async function setup(
  state: { canShare: boolean; link: ReturnType<typeof link> | null },
  perms: string[] = [],
  { attachment = file, server = { configured: true, canConfigure: false } } = {},
) {
  const client = {
    shareConfig: vi.fn(async () => server),
    getAttachmentShare: vi.fn(async () => state),
    createAttachmentShare: vi.fn(async (_id: string, _o: object): Promise<any> => ({ created: true, link: link('new') })),
    revokeAttachmentShare: vi.fn(async () => {}),
  };
  let shares!: AttachmentShares;
  createRoot((dispose) => {
    shares = createAttachmentShares(client as any, (p) => perms.includes(p));
    cleanup.push(dispose);
  });
  const el = document.createElement('div');
  document.body.append(el);
  cleanup.push(
    render(
      () => (
        <>
          <MessageAttachments attachments={[attachment]} group="m" shares={shares} />
          <ShareLinkDialog shares={shares} />
        </>
      ),
      el,
    ),
    () => el.remove(),
  );
  await flushPromises();
  flush();
  const button = (text: string) =>
    [...el.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === text) as HTMLElement | undefined;
  const press = async (text: string) => {
    button(text)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    flush();
  };
  const more = () => el.querySelector(`void-button[aria-label="More options for ${attachment.filename}"]`);
  /** Opens the options menu in the file's card, and picks Public link. */
  const share = async () => {
    const menu = el.querySelector('.sf-file-options')!;
    expect([...menu.querySelectorAll('void-dropdown-menu-item')].map((i) => i.textContent?.trim())).toEqual(['Public link']);
    menu.dispatchEvent(new CustomEvent('void-select', { detail: { value: 'share' } }));
    await flushPromises();
    flush();
  };
  const hover = async () => {
    el.querySelector('.sf-msg__files > *')!.dispatchEvent(new Event('pointerover', { bubbles: true }));
    await flushPromises();
    flush();
  };
  const url = () => el.querySelector('.sf-share-dialog void-input')?.getAttribute('value') ?? (el.querySelector('.sf-share-dialog void-input') as any)?.value;
  return { el, client, button, press, more, share, hover, url, shares };
}

describe('public links', () => {
  it('offers the action to those who may share, and makes a link with the chosen expiry', async () => {
    const { el, client, button, press, share, url } = await setup({ canShare: true, link: null }, ['share_media']);
    await share();
    expect(client.getAttachmentShare).toHaveBeenCalledWith('att_1');
    const options = [...el.querySelectorAll('.sf-share-dialog option')].map((o) => o.textContent);
    expect(options).toEqual(['5 minutes', '1 hour', '24 hours', '7 days', '30 days', '90 days']);
    await press('Create link');
    expect(client.createAttachmentShare).toHaveBeenCalledWith('att_1', { ttlSeconds: 86400, replace: false });
    expect(url()).toBe('https://fort.example/s/new');
    expect(button('Copy link')).toBeTruthy();
    expect(button('Revoke')).toBeTruthy();
  });

  it('shows a reader an existing link to copy, without the controls to change it', async () => {
    const { el, button, press, more, share, hover, url } = await setup({ canShare: false, link: link('old') });
    expect(more()).toBeNull();
    await hover();
    const writeText = vi.fn(async () => {});
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    try {
      await share();
      expect(el.querySelector('.sf-share-dialog')!.textContent).toContain('An active public link already exists');
      expect(url()).toBe('https://fort.example/s/old');
      await press('Copy link');
      expect(writeText).toHaveBeenCalledWith('https://fort.example/s/old');
      expect(button('Copied')).toBeTruthy();
      expect(button('Revoke')).toBeUndefined();
      expect(button('Replace link')).toBeUndefined();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('shows nothing to a reader when there is no link', async () => {
    const { more, hover, client } = await setup({ canShare: false, link: null });
    await hover();
    await hover();
    expect(client.getAttachmentShare).toHaveBeenCalledTimes(1);
    expect(more()).toBeNull();
  });

  it('goes by the channel over the role once it is known', async () => {
    const { more, hover } = await setup({ canShare: false, link: null }, ['share_media']);
    expect(more()).toBeTruthy();
    await hover();
    expect(more()).toBeNull();
  });

  it('replaces and revokes an existing link', async () => {
    const { el, client, press, share, url, button } = await setup({ canShare: true, link: link('old') }, ['share_media']);
    await share();
    await press('Replace link');
    expect(client.createAttachmentShare).toHaveBeenCalledWith('att_1', { ttlSeconds: 86400, replace: true });
    expect(url()).toBe('https://fort.example/s/new');
    await press('Revoke');
    expect(client.revokeAttachmentShare).toHaveBeenCalledWith('att_1');
    expect(el.querySelector('.sf-share-dialog void-input')).toBeNull();
    expect(button('Create link')).toBeTruthy();
  });

  it('shows the link someone else made meanwhile, and why the server refused', async () => {
    const { el, client, press, share, url } = await setup({ canShare: true, link: null }, ['share_media']);
    await share();
    client.createAttachmentShare.mockRejectedValueOnce(new Error('permission denied: share_media'));
    await press('Create link');
    expect(el.querySelector('.sf-share-dialog void-alert')!.textContent).toContain('permission denied');
    client.createAttachmentShare.mockResolvedValueOnce({ created: false, link: link('theirs') });
    await press('Create link');
    expect(url()).toBe('https://fort.example/s/theirs');
    expect(el.textContent).toContain('An active public link already exists');
  });

  it('has the options inside the card of every kind of file, and no button beside one', async () => {
    const kinds = [
      { file, card: 'void-file-chip' },
      { file: { ...file, filename: 'notes.pdf', contentType: 'application/pdf' }, card: '.sf-doc-file' },
      { file: { ...file, filename: 'clip.mp4', contentType: 'video/mp4', inline: true }, card: '.sf-media-player' },
      { file: { ...file, filename: 'song.mp3', contentType: 'audio/mpeg', inline: true }, card: '.sf-media-player' },
    ];
    for (const kind of kinds) {
      const { el, more, share, shares } = await setup({ canShare: true, link: null }, ['share_media'], { attachment: kind.file });
      const button = more()!;
      expect(button.closest(kind.card), kind.file.filename).not.toBeNull();
      expect(button.getAttribute('variant')).toBe('ghost');
      expect(button.textContent?.trim()).toBe('');
      const files = el.querySelector('.sf-msg__files')!;
      expect(files.children).toHaveLength(1);
      expect(files.firstElementChild!.matches(kind.card)).toBe(true);
      // Only the bar of the large view has it as a button.
      for (const b of files.querySelectorAll('.sf-share-button')) expect(b.closest('.sf-viewer-header')).not.toBeNull();
      await share();
      expect(shares.target()?.filename).toBe(kind.file.filename);
    }
  });

  it('keeps the chip when the options come, so a press on it is not lost', async () => {
    const { el, more, hover } = await setup({ canShare: true, link: null });
    const chip = el.querySelector('void-file-chip')!;
    expect(more()).toBeNull();
    expect(chip.querySelector('void-file-chip-actions')).toBeNull();
    await hover();
    expect(more()).toBeTruthy();
    expect(more()!.closest('void-file-chip')).toBe(chip);
    expect(el.querySelector('void-file-chip')).toBe(chip);
  });

  it('leaves the options where they are when the look-up answers, so an open menu keeps the focus', async () => {
    const { el, more, hover, client } = await setup({ canShare: true, link: null }, ['share_media']);
    const chip = el.querySelector('void-file-chip') as any;
    await chip.updateComplete;
    const item = el.querySelector<HTMLElement>('void-dropdown-menu-item')!;
    item.tabIndex = -1;
    item.focus();
    expect(document.activeElement).toBe(item);
    await hover();
    expect(client.getAttachmentShare).toHaveBeenCalledTimes(1);
    expect(more()!.closest('void-file-chip')).toBe(chip);
    expect(document.activeElement).toBe(item);
  });

  describe('without a public address', () => {
    const noAddress = { ...link('old'), url: '' };

    it('tells who can set one where, and offers to make links once it is set', async () => {
      const { el, client, button, press, share, shares } = await setup({ canShare: true, link: null }, ['share_media'], {
        server: { configured: false, canConfigure: true },
      });
      await share();
      expect(client.shareConfig).toHaveBeenCalledTimes(2);
      expect(el.querySelector('.sf-share-dialog void-alert')!.textContent).toContain('Settings → Server → Public Link Address');
      expect(el.querySelector('.sf-share-dialog void-select')).toBeNull();
      expect(button('Create link')).toBeUndefined();
      client.shareConfig.mockResolvedValueOnce({ configured: true, canConfigure: true });
      await shares.refresh();
      flush();
      expect(el.querySelector('.sf-share-dialog void-alert')).toBeNull();
      await press('Create link');
      expect(client.createAttachmentShare).toHaveBeenCalledTimes(1);
    });

    it('hides the action from everyone else until the address is set', async () => {
      const { client, more, hover, shares } = await setup({ canShare: true, link: null }, ['share_media'], {
        server: { configured: false, canConfigure: false },
      });
      expect(more()).toBeNull();
      await hover();
      expect(more()).toBeNull();
      client.shareConfig.mockRejectedValueOnce(new Error('HTTP 502'));
      await shares.refresh();
      flush();
      expect(more()).toBeNull();
      client.shareConfig.mockResolvedValueOnce({ configured: true, canConfigure: false });
      await shares.refresh();
      flush();
      expect(more()).toBeTruthy();
    });

    it('still lets those who may share revoke an earlier link, without showing an address', async () => {
      const { el, client, button, press, share, hover, url } = await setup({ canShare: true, link: noAddress }, ['share_media'], {
        server: { configured: false, canConfigure: false },
      });
      await hover();
      await share();
      expect(el.querySelector('.sf-share-dialog')!.textContent).toContain('Public links are not enabled on this server.');
      expect(url()).toBeUndefined();
      expect(button('Copy link')).toBeUndefined();
      expect(button('Replace link')).toBeUndefined();
      await press('Revoke');
      expect(client.revokeAttachmentShare).toHaveBeenCalledWith('att_1');
      expect(button('Revoke')).toBeUndefined();
      expect(button('Create link')).toBeUndefined();
    });

    it('shows readers nothing of an earlier link', async () => {
      const { more, hover } = await setup({ canShare: false, link: noAddress }, [], {
        server: { configured: false, canConfigure: false },
      });
      await hover();
      expect(more()).toBeNull();
    });

    it('asks again when the server refuses because the address was cleared', async () => {
      const { el, client, button, press, share } = await setup({ canShare: true, link: null }, ['share_media']);
      await share();
      expect(client.shareConfig).toHaveBeenCalledTimes(1);
      client.shareConfig.mockResolvedValueOnce({ configured: false, canConfigure: false });
      client.createAttachmentShare.mockRejectedValueOnce(Object.assign(new Error('public links are not configured'), { status: 503 }));
      await press('Create link');
      expect(el.querySelector('.sf-share-dialog')!.textContent).toContain('Public links are not enabled on this server.');
      expect(button('Create link')).toBeUndefined();
    });
  });
});
