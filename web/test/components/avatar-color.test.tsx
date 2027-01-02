// SPDX-License-Identifier: Apache-2.0
// Somebody's avatar has one colour, picked from their username, wherever Chat draws it.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import type { DM, User } from '@workfort/sharkfin-client';
import '@voidable/ui/components/avatar';

const api = vi.hoisted(() => ({ attachmentStorage: vi.fn(), attachmentRetention: vi.fn() }));
vi.mock('../../src/client', () => ({ getClient: () => api }));

import { ChannelHeader } from '../../src/components/channel-header';
import { DMDialog } from '../../src/components/dm-dialog';
import { Message } from '../../src/components/message';
import { QuickSwitcher } from '../../src/components/quick-switcher';
import { SenderAvatar } from '../../src/components/sender-avatar';
import { ChannelSidebar } from '../../src/components/sidebar';
import { StoragePage } from '../../src/components/storage-page';
import { flushPromises } from '../helpers';

const sam: User = { username: 'sam-rivera', displayName: 'Sam Rivera', online: true, type: 'user' };
const dms: DM[] = [{ channel: 'dm_me_sam', participants: ['me', 'sam-rivera'], participant: 'sam-rivera' }];

const undo: (() => void)[] = [];
afterEach(() => undo.splice(0).forEach((f) => f()));

/** The first avatar in what `component` draws, once it has its colour. */
async function avatar(component: () => any): Promise<Element> {
  const el = document.createElement('div');
  document.body.appendChild(el);
  const dispose = render(component, el);
  undo.push(() => { dispose(); el.remove(); });
  for (let i = 0; i < 4; i++) await flushPromises();
  const found = el.querySelector('void-avatar')!;
  expect(found).toBeTruthy();
  return found;
}
const look = (el: Element) => ({
  color: el.getAttribute('color'), key: el.getAttribute('color-key'), drawn: el.getAttribute('data-void-color'),
});
const senderAvatar = (over: Partial<Parameters<typeof SenderAvatar>[0]> = {}) =>
  avatar(() => <SenderAvatar username="sam-rivera" type="user" user={sam} size="md" {...over} />);

describe('avatar colour', () => {
  it('is the same with a name of its own and beside the name', async () => {
    const named = await senderAvatar();
    const beside = await senderAvatar({ 'aria-hidden': 'true' });
    expect(named.getAttribute('alt')).toBe('Sam Rivera');
    expect(beside.getAttribute('aria-hidden')).toBe('true');
    expect(look(named)).toEqual({ color: 'auto', key: 'sam-rivera', drawn: expect.stringMatching(/^[1-8]$/) });
    expect(look(beside)).toEqual(look(named));
  });

  it('stays when the display name changes, also for a service, whose display name is shown', async () => {
    for (const type of ['user', 'agent', 'service']) {
      const before = await senderAvatar({ type });
      const after = await senderAvatar({ type, user: { ...sam, displayName: 'Robin' } });
      const unlisted = await senderAvatar({ type, user: undefined });
      expect(look(before).key).toBe('sam-rivera');
      expect(look(after)).toEqual(look(before));
      expect(look(unlisted)).toEqual(look(before));
    }
  });

  it("is not drawn behind a service's icon", async () => {
    const icon = await senderAvatar({ type: 'service', user: { ...sam, avatarUrl: '/a/1' } });
    expect(icon.getAttribute('src')).toBe('/a/1');
    expect(icon.hasAttribute('data-void-color')).toBe(false);
  });

  it('is the same in every place', async () => {
    api.attachmentStorage.mockResolvedValue({
      channels: [{
        channelUuid: 'u-1', channel: 'dm_me_sam', channelType: 'dm', attachmentCount: 1, liveBytes: 10,
        mediaKinds: [{ mediaKind: 'image', attachmentCount: 1, liveBytes: 10 }], canPrune: false,
      }],
      totalAttachmentCount: 1, totalLiveBytes: 10, totalMediaKinds: [{ mediaKind: 'image', attachmentCount: 1, liveBytes: 10 }],
      canPruneFort: false,
    });
    api.attachmentRetention.mockRejectedValue(new Error('no'));
    const none = () => {};
    const places: Record<string, () => any> = {
      message: () => <Message from="sam-rivera" fromType="user" sender={sam} body="hi" sentAt="2027-01-01T12:00:00Z" />,
      'comment card': () => (
        <Message
          from="service-x" fromType="service" body="x" sentAt="2027-01-01T12:00:00Z"
          serviceCard={{ layout: 'comment', actor: { username: 'sam-rivera', displayName: 'Sam Rivera' }, markdown: 'hi' }}
        />
      ),
      header: () => <ChannelHeader name="dm_me_sam" displayName="sam-rivera" isDM />,
      sidebar: () => (
        <ChannelSidebar channels={[]} dms={dms} unreads={[]} users={[sam]} activeChannel="" onSelectChannel={none} currentUsername="me" />
      ),
      switcher: () => (
        <QuickSwitcher open channels={[]} dms={dms} unreads={[]} users={[sam]} activeChannel="" currentUsername="me" onSelect={none} onClose={none} />
      ),
      'user picker': () => <DMDialog users={[sam]} currentUsername="me" open onSelect={none} onClose={none} />,
      storage: () => <StoragePage channels={[]} dms={dms} onSelectChannel={none} onRemoved={none} />,
    };
    const expected = look(await senderAvatar());
    for (const [place, component] of Object.entries(places)) {
      let found = await avatar(component);
      if (place === 'comment card') found = found.ownerDocument.querySelector('.sf-service-card__avatar')!;
      expect(look(found), place).toEqual(expected);
    }
  });
});
