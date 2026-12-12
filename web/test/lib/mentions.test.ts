// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Channel, User } from '@workfort/sharkfin-client';
import {
  applyCompletion,
  detectTrigger,
  filterChannels,
  filterUsers,
  parseMessageSegments,
} from '../../src/lib/mentions';

describe('detectTrigger', () => {
  it('detects @ and # at start and after whitespace or opening punctuation', () => {
    expect(detectTrigger('@', 1)).toEqual({ kind: '@', query: '', start: 0, end: 1 });
    expect(detectTrigger('@al', 3)).toEqual({ kind: '@', query: 'al', start: 0, end: 3 });
    expect(detectTrigger('hey @agent-a', 12)).toEqual({ kind: '@', query: 'agent-a', start: 4, end: 12 });
    expect(detectTrigger('see (#gen', 9)).toEqual({ kind: '#', query: 'gen', start: 5, end: 9 });
    expect(detectTrigger('check #', 7)).toEqual({ kind: '#', query: '', start: 6, end: 7 });
  });

  it('ignores emails, URLs, and whitespace-separated tokens', () => {
    expect(detectTrigger('mail@example', 12)).toBeNull();
    expect(detectTrigger('https://example.com/#frag', 25)).toBeNull();
    expect(detectTrigger('@alice ', 7)).toBeNull();
    expect(detectTrigger('hello world', 11)).toBeNull();
  });

  it('detects trigger at caret inside middle of string', () => {
    const text = 'ping @al in #gen';
    expect(detectTrigger(text, 8)).toEqual({ kind: '@', query: 'al', start: 5, end: 8 });
  });
});

describe('applyCompletion', () => {
  it('replaces query and adds trailing space unless one already exists', () => {
    const t1 = detectTrigger('hi @al', 6)!;
    expect(applyCompletion('hi @al', t1, 'alice')).toEqual({ text: 'hi @alice ', caret: 10 });

    const text2 = 'see #gen later';
    const t2 = detectTrigger(text2, 8)!;
    expect(applyCompletion(text2, t2, 'general')).toEqual({ text: 'see #general later', caret: 13 });
  });
});

describe('filterUsers and filterChannels', () => {
  const users: User[] = [
    { username: 'charlie', online: false, type: 'user' },
    { username: 'bob-bot', online: false, type: 'agent' },
    { username: 'alice', online: true, type: 'user' },
    { username: 'agent-alice', online: true, type: 'agent' },
  ];

  const channels: Channel[] = [
    { name: 'random', public: true, member: false },
    { name: 'general', public: true, member: true },
    { name: 'agent-ops', public: true, member: false },
    { name: 'engineering', public: true, member: true },
  ];

  it('sorts prefix matches first, then online/member status, then alphabetical', () => {
    expect(filterUsers(users, '').map((u) => u.username)).toEqual([
      'agent-alice',
      'alice',
      'bob-bot',
      'charlie',
    ]);
    expect(filterUsers(users, 'al').map((u) => u.username)).toEqual([
      'alice',
      'agent-alice',
    ]);
    expect(filterChannels(channels, 'gen').map((c) => c.name)).toEqual([
      'general',
      'agent-ops',
    ]);
    expect(filterChannels(channels, 'gene').map((c) => c.name)).toEqual([
      'general',
    ]);
    expect(filterChannels(channels, 'en').map((c) => c.name)).toEqual([
      'engineering',
      'general',
      'agent-ops',
    ]);
  });
});

describe('parseMessageSegments', () => {
  it('highlights valid @mentions and #channels while preserving emails/URLs', () => {
    const knownUsers = new Set(['alice', 'agent-infra']);
    const knownChannels = new Set(['general']);
    const segs = parseMessageSegments(
      'Hey @alice and @agent-infra check #general, mail@alice.com, and @unknown #missing',
      knownUsers,
      knownChannels,
    );

    expect(segs).toEqual([
      { type: 'text', value: 'Hey ' },
      { type: 'mention', value: 'alice' },
      { type: 'text', value: ' and ' },
      { type: 'mention', value: 'agent-infra' },
      { type: 'text', value: ' check ' },
      { type: 'channel', value: 'general', navigable: true },
      { type: 'text', value: ', mail@alice.com, and @unknown #missing' },
    ]);
  });

  it('recognizes @all broadcast mentions even with knownUsers filtering while ignoring emails', () => {
    const knownUsers = new Set(['alice']);
    const segs = parseMessageSegments('Notice @all and @ALL, not foo@all.com', knownUsers);
    expect(segs).toEqual([
      { type: 'text', value: 'Notice ' },
      { type: 'mention', value: 'all' },
      { type: 'text', value: ' and ' },
      { type: 'mention', value: 'ALL' },
      { type: 'text', value: ', not foo@all.com' },
    ]);
  });

  it('parses shorthand #channel#id and #channel/id message references while preserving plain #channel', () => {
    const knownChannels = new Set(['sharkfin', 'human-needed']);
    const segs = parseMessageSegments(
      'See #sharkfin#1442, #human-needed/99, #sharkfin, and #unknown#12',
      undefined,
      knownChannels,
    );

    expect(segs).toEqual([
      { type: 'text', value: 'See ' },
      { type: 'message-ref', channel: 'sharkfin', messageId: 1442, label: '#sharkfin#1442', navigable: true },
      { type: 'text', value: ', ' },
      { type: 'message-ref', channel: 'human-needed', messageId: 99, label: '#human-needed/99', navigable: true },
      { type: 'text', value: ', ' },
      { type: 'channel', value: 'sharkfin', navigable: true },
      { type: 'text', value: ', and #unknown#12' },
    ]);
  });
});
