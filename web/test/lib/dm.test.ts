// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { dmPeerName, userPresenceStatus } from '../../src/lib/dm';

describe('dm helper', () => {
  it('resolves peer username from participants array or fallback participant', () => {
    expect(dmPeerName({ channel: 'dm_a_b', participants: ['alice', 'bob'] }, 'alice')).toBe('bob');
    expect(dmPeerName({ channel: 'dm_a_b', participants: ['alice', 'bob'] }, 'bob')).toBe('alice');
    expect(dmPeerName({ channel: 'dm_a_b', participants: [], participant: 'bob' }, 'alice')).toBe('bob');
    expect(dmPeerName({ channel: 'dm_a_b', participants: [] })).toBe('dm_a_b');
  });

  it('maps user presence state to void-status-dot values', () => {
    expect(userPresenceStatus(undefined)).toBe('offline');
    expect(userPresenceStatus({ username: 'a', online: false, type: 'user' })).toBe('offline');
    expect(userPresenceStatus({ username: 'a', online: true, type: 'user', state: 'idle' })).toBe('away');
    expect(userPresenceStatus({ username: 'a', online: true, type: 'user', state: 'active' })).toBe('online');
  });
});
