// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { User } from '@workfort/sharkfin-client';
import { Message } from '../../src/components/message';
import { SenderAvatar, senderName } from '../../src/components/sender-avatar';

const service: User = { username: 'service-x', displayName: 'App X', online: true, type: 'service', avatarUrl: '/a/1' };

let dispose: (() => void) | undefined;
afterEach(() => dispose?.());

function mount(component: () => any) {
  const el = document.createElement('div');
  dispose = render(component, el);
  return el;
}
const prop = (el: Element, name: 'src' | 'initials') => (el as any)[name] ?? el.getAttribute(name);

describe('SenderAvatar', () => {
  it("has a service's icon, and follows changes to it", () => {
    const [user, setUser] = createSignal<User>(service);
    const el = mount(() => <SenderAvatar username="service-x" type="service" user={user()} size="md" />);
    const avatar = el.querySelector('void-avatar')!;
    expect(prop(avatar, 'src')).toBe('/a/1');
    setUser({ ...service, avatarUrl: '/a/2' });
    flush();
    expect(prop(avatar, 'src')).toBe('/a/2');
    setUser({ ...service, avatarUrl: undefined });
    flush();
    expect(prop(avatar, 'src')).toBe('');
    expect(prop(avatar, 'initials')).toBe('AX');
  });

  it('has the picture of anyone who set one, in a circle unless it is a service', () => {
    for (const type of ['user', 'agent', 'service']) {
      const avatar = mount(() => <SenderAvatar username="service-x" type={type} user={service} size="md" />).querySelector('void-avatar')!;
      expect(prop(avatar, 'src')).toBe('/a/1');
      expect(avatar.classList.contains('sf-sender-avatar--service')).toBe(type === 'service');
      dispose!();
    }
  });

  it('has the initials of the display name, else of the username, and always the color of the username', () => {
    const avatar = (user?: User) =>
      mount(() => <SenderAvatar username="service-x" type="user" user={user} size="md" />).querySelector('void-avatar')!;
    const named = avatar({ ...service, avatarUrl: undefined });
    expect([prop(named, 'src'), prop(named, 'initials'), named.getAttribute('alt') ?? (named as any).alt]).toEqual(['', 'AX', 'App X']);
    expect(named.getAttribute('color') ?? (named as any).color).toBe('auto');
    const key = (el: Element) => (el as any).colorKey ?? el.getAttribute('color-key');
    expect(key(named)).toBe('service-x');
    dispose!();
    const unnamed = avatar();
    expect(prop(unnamed, 'initials')).toBe('SX');
    expect(key(unnamed)).toBe('service-x');
  });
});

describe('senderName', () => {
  it('is the display name of services only', () => {
    expect(senderName('service-x', 'service', service)).toBe('App X');
    expect(senderName('service-x', 'service')).toBe('service-x');
    expect(senderName('alice', 'user', { ...service, displayName: 'Alice' })).toBe('alice');
  });

  it('is beside the icon in a message', () => {
    const el = mount(() => <Message from="service-x" fromType="service" sender={service} body="done" sentAt="2026-03-15T09:14:00Z" />);
    expect(el.querySelector('.sf-msg__author')!.textContent).toBe('App X');
    expect(prop(el.querySelector('.sf-msg__avatar')!, 'src')).toBe('/a/1');
  });
});
