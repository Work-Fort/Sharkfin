// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { scopeChatBasePath, scopeCleanUrl } from '../../src/lib/deeplink';

const at = (url: string) => {
  const u = new URL(url, 'http://host.test');
  return { pathname: u.pathname, search: u.search, hash: u.hash };
};

describe('scopeCleanUrl (#scope#924)', () => {
  it("finds Scope's chat mount", () => {
    expect(scopeChatBasePath('/forts/home/chat')).toBe('/forts/home/chat');
    expect(scopeChatBasePath('/forts/home/chat/c/general/3')).toBe('/forts/home/chat');
    expect(scopeChatBasePath('/forts/home/chatter')).toBeNull();
    expect(scopeChatBasePath('/ui/')).toBeNull();
    expect(scopeChatBasePath('/')).toBeNull();
  });

  it('drops channel, seq and message_id, keeping other params', () => {
    expect(scopeCleanUrl(at('/forts/home/chat?channel=general&seq=3&tab=x'))).toBe('/forts/home/chat?tab=x');
    expect(scopeCleanUrl(at('/forts/home/chat?channel=general&message_id=9'))).toBe('/forts/home/chat');
    expect(scopeCleanUrl(at('/forts/home/chat?messageId=9'))).toBe('/forts/home/chat');
  });

  it('drops a /c/<channel>/<seq> path and a #msg- hash', () => {
    expect(scopeCleanUrl(at('/forts/home/chat/c/general/3'))).toBe('/forts/home/chat');
    expect(scopeCleanUrl(at('/forts/home/chat#msg-12'))).toBe('/forts/home/chat');
    expect(scopeCleanUrl(at('/forts/home/chat#settings'))).toBeNull();
  });

  it('leaves a clean Scope URL and every standalone URL alone', () => {
    expect(scopeCleanUrl(at('/forts/home/chat'))).toBeNull();
    expect(scopeCleanUrl(at('/forts/home/chat?tab=x'))).toBeNull();
    expect(scopeCleanUrl(at('/?channel=general&seq=3'))).toBeNull();
    expect(scopeCleanUrl(at('/ui/?channel=general&seq=3'))).toBeNull();
  });
});
