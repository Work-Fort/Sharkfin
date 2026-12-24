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

function setup(state: { canShare: boolean; link: ReturnType<typeof link> | null }, perms: string[] = []) {
  const client = {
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
          <MessageAttachments attachments={[file]} group="m" shares={shares} />
          <ShareLinkDialog shares={shares} />
        </>
      ),
      el,
    ),
    () => el.remove(),
  );
  const button = (text: string) =>
    [...el.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === text) as HTMLElement | undefined;
  const press = async (text: string) => {
    button(text)!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();
    flush();
  };
  const hover = async () => {
    el.querySelector('.sf-msg__files > *')!.dispatchEvent(new Event('pointerover', { bubbles: true }));
    await flushPromises();
    flush();
  };
  const url = () => el.querySelector('.sf-share-dialog void-input')?.getAttribute('value') ?? (el.querySelector('.sf-share-dialog void-input') as any)?.value;
  return { el, client, button, press, hover, url, shares };
}

describe('public links', () => {
  it('offers the action to those who may share, and makes a link with the chosen expiry', async () => {
    const { el, client, button, press, url } = setup({ canShare: true, link: null }, ['share_media']);
    await press('Public link');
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
    const { el, button, press, hover, url } = setup({ canShare: false, link: link('old') });
    expect(button('Public link')).toBeUndefined();
    await hover();
    const writeText = vi.fn(async () => {});
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    try {
      await press('Public link');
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
    const { button, hover, client } = setup({ canShare: false, link: null });
    await hover();
    await hover();
    expect(client.getAttachmentShare).toHaveBeenCalledTimes(1);
    expect(button('Public link')).toBeUndefined();
  });

  it('goes by the channel over the role once it is known', async () => {
    const { button, hover } = setup({ canShare: false, link: null }, ['share_media']);
    expect(button('Public link')).toBeTruthy();
    await hover();
    expect(button('Public link')).toBeUndefined();
  });

  it('replaces and revokes an existing link', async () => {
    const { el, client, press, url, button } = setup({ canShare: true, link: link('old') }, ['share_media']);
    await press('Public link');
    await press('Replace link');
    expect(client.createAttachmentShare).toHaveBeenCalledWith('att_1', { ttlSeconds: 86400, replace: true });
    expect(url()).toBe('https://fort.example/s/new');
    await press('Revoke');
    expect(client.revokeAttachmentShare).toHaveBeenCalledWith('att_1');
    expect(el.querySelector('.sf-share-dialog void-input')).toBeNull();
    expect(button('Create link')).toBeTruthy();
  });

  it('shows the link someone else made meanwhile, and why the server refused', async () => {
    const { el, client, press, url } = setup({ canShare: true, link: null }, ['share_media']);
    await press('Public link');
    client.createAttachmentShare.mockRejectedValueOnce(new Error('permission denied: share_media'));
    await press('Create link');
    expect(el.querySelector('.sf-share-dialog void-alert')!.textContent).toContain('permission denied');
    client.createAttachmentShare.mockResolvedValueOnce({ created: false, link: link('theirs') });
    await press('Create link');
    expect(url()).toBe('https://fort.example/s/theirs');
    expect(el.textContent).toContain('An active public link already exists');
  });
});
