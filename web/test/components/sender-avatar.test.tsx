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

  it('has initials for people, agents and unlisted services', () => {
    for (const [type, user] of [['user', service], ['agent', service], ['service', undefined]] as const) {
      const el = mount(() => <SenderAvatar username="service-x" type={type} user={user} size="md" />);
      expect(prop(el.querySelector('void-avatar')!, 'src')).toBe('');
      expect(prop(el.querySelector('void-avatar')!, 'initials')).toBe('SX');
      dispose!();
    }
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
