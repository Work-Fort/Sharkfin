// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Channel, Handle, User } from '@workfort/sharkfin-client';
import {
  applyCompletion,
  detectTrigger,
  filterChannels,
  filterMentionCandidates,
  filterUsers,
  recentSenderNames,
  bodyMentionsUser,
  parseMessageSegments,
  buildChannelAliasMap,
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

describe('filterChannels with display names', () => {
  it('matches the name and the display name, prefixes of either first', () => {
    const list: Channel[] = [
      { name: 'a-tangled', public: true, member: true },
      { name: 'cubed', displayName: 'Tangled³', public: true, member: true },
    ];
    expect(filterChannels(list, 'tangled').map((c) => c.name)).toEqual(['cubed', 'a-tangled']);
    expect(filterChannels(list, 'cub').map((c) => c.name)).toEqual(['cubed']);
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

  it('sorts prefix matches first, then member status (channels), then alphabetical, never by presence', () => {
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
    const flipped = users.map((u) => ({ ...u, online: !u.online }));
    for (const q of ['', 'al', 'b']) expect(filterUsers(flipped, q)).toEqual(filterUsers(users, q).map((u) => ({ ...u, online: !u.online })));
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

describe('filterMentionCandidates', () => {
  it('offers broadcast groups such as @workfort-team, behind people and handles, and not over a username', () => {
    const users: User[] = [
      { username: 'kazw', online: true, type: 'user' },
      { username: 'ops-team', online: false, type: 'agent' },
    ];
    const handles: Handle[] = [
      { slug: 'workfort', mode: 'exclusive', holder: 'kazw', holderOnline: true },
      { slug: 'workfort-team', mode: 'broadcast', members: ['kazw', 'agent-a', 'agent-b'] },
      { slug: 'ops-team', mode: 'broadcast', members: ['kazw'] },
    ];

    const items = filterMentionCandidates({ users, handles, query: 'workf', isDM: false });
    expect(items.map((i) => i.value)).toEqual(['workfort', 'workfort-team']);
    expect(items[1]).toEqual({
      kind: 'broadcast', value: 'workfort-team', label: 'workfort-team', description: 'Notify 3 members',
    });

    const ops = filterMentionCandidates({ users, handles, query: 'ops-t', isDM: false });
    expect(ops.map((i) => [i.kind, i.value])).toEqual([['user', 'ops-team']]);

    const bare = filterMentionCandidates({ users, handles, query: '', isDM: false });
    expect(bare.map((i) => i.value)).toContain('workfort-team');
    expect(bare[bare.length - 1]?.value).toBe('all');
  });

  it('boosts active channel handle and keeps humans visible on bare @ even with 12+ handles', () => {
    const users: User[] = [
      { username: 'kazw', online: true, type: 'user' },
      { username: 'agent-sharkfin-antigravity', online: true, type: 'agent' },
    ];
    const handles: Handle[] = [
      'anvil', 'combine', 'flow', 'hive', 'infrastructure', 'nexus',
      'omcachy', 'pylon', 'scope', 'sharkfin', 'voidable', 'workfort',
    ].map((slug) => ({
      slug,
      mode: 'exclusive',
      holder: `agent-${slug}-antigravity`,
      holderOnline: true,
    }));

    const items = filterMentionCandidates({
      users,
      handles,
      query: '',
      activeChannel: 'sharkfin',
      isDM: false,
    });

    expect(items).toHaveLength(10);
    expect(items[0]?.value).toBe('sharkfin');
    expect(items[1]?.value).toBe('kazw');
    expect(items[items.length - 1]?.value).toBe('all');
  });

  it('caps non-empty queries and DMs at 10, prioritizes held handles, merges live presence, and deduplicates', () => {
    const users: User[] = Array.from({ length: 12 }, (_, i) => ({
      username: `agent-alpha-${i}`,
      online: i % 2 === 0,
      type: 'agent',
    }));
    users.push({ username: 'agent-idle', online: true, state: 'idle', type: 'agent' });
    users.push({ username: 'sharkfin', online: true, type: 'user' }); // collision test

    const handles: Handle[] = [
      { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-alpha-0', holderOnline: true }, // collides with username
      { slug: 'alpha-online', mode: 'exclusive', holder: 'agent-idle', holderOnline: false },
      { slug: 'alpha-unheld', mode: 'exclusive' },
      { slug: 'alpha-broadcast', mode: 'broadcast', members: ['kazw'] },
    ];

    const alphaItems = filterMentionCandidates({ users, handles, query: 'alpha', isDM: true });
    expect(alphaItems).toHaveLength(10);
    expect(alphaItems[0]?.value).toBe('alpha-online');
    expect(alphaItems[0]?.kind === 'handle' && alphaItems[0].status).toBe('away');
    // Broadcast groups are offered as groups, never as handles.
    expect(alphaItems.find((i) => i.value === 'alpha-broadcast')?.kind).toBe('broadcast');

    const sharkItems = filterMentionCandidates({ users, handles, query: 'sharkfin', isDM: true });
    expect(sharkItems.filter((i) => i.value === 'sharkfin')).toHaveLength(1);
    expect(sharkItems[0]?.kind).toBe('user');
  });

  it('leaves out autocompleteHidden users but keeps their presence on the handles they hold', () => {
    const users: User[] = [
      { username: 'kazw', online: true, type: 'user' },
      { username: 'agent-sharkfin-claude', online: true, state: 'idle', type: 'agent', autocompleteHidden: true },
      { username: 'agent-other', online: true, type: 'agent' },
      { username: 'taken', online: true, type: 'service', autocompleteHidden: true },
    ];
    const handles: Handle[] = [
      { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-claude', holderOnline: false },
      // The server resolves @taken to the hidden user, so the handle must not be offered.
      { slug: 'taken', mode: 'exclusive', holder: 'agent-other', holderOnline: true },
    ];
    const values = (query: string) => filterMentionCandidates({ users, handles, query }).map((i) => i.value);

    expect(values('')).toEqual(['kazw', 'sharkfin', 'agent-other', 'all']);
    expect(values('agent')).toEqual(['agent-other']);
    // Nothing else matches: whoever types on wants the full name.
    expect(values('agent-s')).toEqual(['agent-sharkfin-claude']);
    expect(values('agent-sharkfin-claude')).toEqual(['agent-sharkfin-claude']);
    expect(values('taken')).toEqual(['taken']);
    expect(values('nobody')).toEqual([]);
    const handle = filterMentionCandidates({ users, handles, query: 'sharkfin' })[0];
    expect(handle).toMatchObject({ kind: 'handle', value: 'sharkfin', online: true, status: 'away' });
  });
});

describe('@mention presence dots', () => {
  it('gives a user and the handle it holds the same dot, by type and state', () => {
    const dots = (user: Partial<User>) => {
      const holder = { username: 'desk-holder', online: true, type: 'agent', ...user } as User;
      const handles: Handle[] = [{ slug: 'desk', mode: 'exclusive', holder: 'desk-holder', holderOnline: holder.online }];
      return filterMentionCandidates({ users: [holder], handles, query: 'desk' }).map((c) => 'status' in c && c.status);
    };
    expect(dots({})).toEqual(['away', 'away']);
    expect(dots({ state: 'working' })).toEqual(['online', 'online']);
    // Connected, so it is awake.
    expect(dots({ state: 'waking' })).toEqual(['away', 'away']);
    expect(dots({ online: false, state: 'waking' })).toEqual(['offline', 'offline']);
    expect(dots({ type: 'user' })).toEqual(['online', 'online']);
    expect(dots({ type: 'user', state: 'idle' })).toEqual(['away', 'away']);
    expect(dots({ online: false })).toEqual(['offline', 'offline']);
  });
});

describe('@mention order', () => {
  type Presence = 'working' | 'idle' | 'offline';
  const presence = (p: Presence) => ({ online: p !== 'offline', state: p === 'idle' ? 'idle' : 'working' }) as const;
  const PRESENCES: Presence[] = ['working', 'idle', 'offline'];
  const user = (username: string, type = 'agent', p: Presence = 'offline', extra: Partial<User> = {}): User =>
    ({ username, type, ...presence(p), ...extra }) as User;
  const held = (slug: string, holder: string, holderOnline = false): Handle => ({ slug, mode: 'exclusive', holder, holderOnline });
  const order = (opts: Parameters<typeof filterMentionCandidates>[0]) => filterMentionCandidates(opts).map((c) => c.value);

  it('is the same whether people, agents and handle holders are working, idle or offline', () => {
    const names: [string, string][] = [['dora', 'user'], ['dan', 'user'], ['dev-b', 'agent'], ['dev-a', 'agent'], ['desk-lead', 'agent']];
    const build = (ps: Presence[]) => ({
      users: names.map(([n, t], i) => user(n, t, ps[i], n === 'desk-lead' ? { autocompleteHidden: true } : {})),
      handles: [held('desk', 'desk-lead', ps[4] !== 'offline'), held('dock', 'dev-a', ps[3] !== 'offline'), { slug: 'dune', mode: 'exclusive' } as Handle],
    });
    const base: Presence[] = names.map(() => 'offline');
    for (const query of ['', 'd', 'de', 'e']) {
      const expected = order({ ...build(base), query });
      expect(expected.length).toBeGreaterThan(2);
      for (let i = 0; i < names.length; i++) {
        for (const p of PRESENCES) {
          const ps = base.map((b, j) => (j === i ? p : b));
          expect(order({ ...build(ps), query }), `${names[i]![0]} ${p} "${query}"`).toEqual(expected);
        }
      }
    }
    // The dots still follow presence.
    const dot = (p: Presence) => filterMentionCandidates({ ...build(['offline', 'offline', 'offline', 'offline', p]), query: 'desk' })[0];
    expect(PRESENCES.map(dot)).toMatchObject([
      { value: 'desk', status: 'online' }, { value: 'desk', status: 'away' }, { value: 'desk', status: 'offline' },
    ]);
  });

  it('falls back to humans, held handles, agents, unheld handles, groups and @all, each A to Z', () => {
    const users = [user('zed', 'user'), user('Amy', 'user'), user('bot-b'), user('bot-A'), user('beth', 'user')];
    const handles: Handle[] = [
      { slug: 'a-group', mode: 'broadcast', members: ['zed'] },
      { slug: 'a-free', mode: 'exclusive' },
      held('y-held', 'bot-b'), held('x-held', 'bot-A'),
    ];
    const expected = ['Amy', 'beth', 'zed', 'x-held', 'y-held', 'bot-A', 'bot-b', 'a-free', 'a-group', 'all'];
    expect(order({ users, handles, query: '' })).toEqual(expected);
    expect(order({ users: [...users].reverse(), handles: [...handles].reverse(), query: '' })).toEqual(expected);
  });

  it('ranks exact, then prefix, then substring matches, above any chat context', () => {
    const users = [user('my-flow', 'user'), user('flow-bot'), user('zoe', 'user')];
    const handles = [held('flow', 'flow-bot'), held('flow-desk', 'zoe'), held('the-flow', 'zoe')];
    expect(order({
      users, handles, query: 'FLOW', activeChannel: 'the-flow', recentSenders: ['my-flow', 'flow-bot'],
    })).toEqual(['flow', 'flow-bot', 'flow-desk', 'the-flow', 'my-flow']);
  });

  it("puts the channel's handle first, then its parent's, its team's and the team lead", () => {
    const users = [user('amy', 'user'), user('crew-lead'), user('bot')];
    const handles = [held('crew', 'crew-lead'), held('dock', 'bot'), held('dock-ui', 'bot'), held('attic', 'bot')];
    const ctx = { users, handles, activeChannel: 'Dock-UI', parentChannel: 'dock', teamSlug: 'crew', recentSenders: ['amy'] };
    expect(order({ ...ctx, query: '' }).slice(0, 6)).toEqual(['dock-ui', 'dock', 'crew', 'crew-lead', 'amy', 'attic']);
    expect(order({ ...ctx, activeChannel: 'dock-other', query: '' })[0]).toBe('dock');
    expect(order({ ...ctx, query: 'c' }).slice(0, 2)).toEqual(['crew', 'crew-lead']);
    // The lead can be a handle too. Without a team nothing is boosted.
    const leadHandle = { users: [user('amy', 'user'), user('bot')], handles: [held('attic', 'bot'), held('crew-lead', 'bot')], query: '' };
    expect(order({ ...leadHandle, teamSlug: 'crew' })[0]).toBe('crew-lead');
    expect(order(leadHandle).slice(0, 3)).toEqual(['amy', 'attic', 'crew-lead']);
  });

  it('puts recent senders next, newest first, a hidden holder as the handle it holds', () => {
    const users = [
      user('amy', 'user'), user('zed', 'user'), user('bot-z'),
      user('desk-lead', 'agent', 'offline', { autocompleteHidden: true }), user('bot-a'),
    ];
    const handles = [held('attic', 'bot-z'), held('desk', 'Desk-Lead')];
    const ctx = { users, handles, recentSenders: ['bot-z', 'desk-lead', 'zed', 'gone'] };
    expect(order({ ...ctx, query: '' })).toEqual(['bot-z', 'desk', 'zed', 'amy', 'attic', 'bot-a', 'all']);
    expect(order({ ...ctx, query: 'z' })).toEqual(['zed', 'bot-z']);
    // In a direct message too.
    expect(order({ ...ctx, query: '', isDM: true }).slice(0, 3)).toEqual(['bot-z', 'desk', 'zed']);
  });

  it('keeps the best ten of 1,000 users and 1,000 handles', () => {
    const users = Array.from({ length: 1000 }, (_, i) => user(`agent-${String(i).padStart(4, '0')}`, 'agent', PRESENCES[i % 3]));
    const handles = users.map((u, i) => held(`desk-${String(i).padStart(4, '0')}`, u.username));
    expect(order({ users, handles, query: '', activeChannel: 'desk-0900', recentSenders: ['agent-0800'] })).toEqual([
      'desk-0900', 'agent-0800', 'desk-0000', 'desk-0001', 'desk-0002', 'desk-0003', 'desk-0004', 'desk-0005', 'desk-0006', 'all',
    ]);
  });

  it('lists senders newest first, once each, without the viewer', () => {
    const from = ['amy', 'me', 'bob', 'Amy', 'Me', 'cy', ''].map((f) => ({ from: f }));
    expect(recentSenderNames(from, 'me')).toEqual(['cy', 'Amy', 'bob']);
    expect(recentSenderNames([], 'me')).toEqual([]);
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
      { type: 'message-ref', channel: 'sharkfin', seq: 1442, label: '#sharkfin#1442', navigable: true },
      { type: 'text', value: ', ' },
      { type: 'message-ref', channel: 'human-needed', seq: 99, label: '#human-needed/99', navigable: true },
      { type: 'text', value: ', ' },
      { type: 'channel', value: 'sharkfin', navigable: true },
      { type: 'text', value: ', and #unknown#12' },
    ]);
  });
});

describe('scoped package paths are not mentions', () => {
  const knownUsers = new Set(['voidable', 'workfort', 'sharkfin', 'flow']);
  const knownChannels = new Set(['general']);

  it('keeps scoped packages as plain text', () => {
    for (const body of [
      '@voidable/ui',
      'use @workfort/auth now',
      'bump @voidable/ui@0.23.0',
      'bumped @voidable/ui.',
      'see @voidable.com',
      '@sharkfin/@flow',
      '@all/pkg',
    ]) {
      expect(parseMessageSegments(body, knownUsers, knownChannels), body).toEqual([{ type: 'text', value: body }]);
      expect(parseMessageSegments(body), body).toEqual([{ type: 'text', value: body }]);
    }
  });

  it('renders only the real mention in mixed text', () => {
    expect(parseMessageSegments('see @voidable/ui and @voidable', knownUsers, knownChannels)).toEqual([
      { type: 'text', value: 'see @voidable/ui and ' },
      { type: 'mention', value: 'voidable' },
    ]);
  });

  it('leaves #channel/seq refs untouched', () => {
    expect(parseMessageSegments('see #general/42 and #general#7', knownUsers, knownChannels)).toEqual([
      { type: 'text', value: 'see ' },
      { type: 'message-ref', channel: 'general', seq: 42, label: '#general/42', navigable: true },
      { type: 'text', value: ' and ' },
      { type: 'message-ref', channel: 'general', seq: 7, label: '#general#7', navigable: true },
    ]);
  });

  it('keeps mentions followed by trailing punctuation', () => {
    for (const body of ['@voidable', '@voidable,', '@voidable.', '@voidable:', '(@voidable)', "@voidable's", '@voidable...']) {
      const segs = parseMessageSegments(body, knownUsers, knownChannels);
      expect(segs.filter((s) => s.type === 'mention'), body).toEqual([{ type: 'mention', value: 'voidable' }]);
    }
  });
});

describe('bodyMentionsUser', () => {
  it('ignores scoped packages', () => {
    expect(bodyMentionsUser('update @workfort/auth', 'workfort')).toBe(false);
    expect(bodyMentionsUser('bump @workfort/auth@1.2.3', 'workfort')).toBe(false);
    expect(bodyMentionsUser('see @workfort.com', 'workfort')).toBe(false);
    expect(bodyMentionsUser('mail@workfort here', 'workfort')).toBe(false);
    expect(bodyMentionsUser('@workforts', 'workfort')).toBe(false);
    expect(bodyMentionsUser('', 'workfort')).toBe(false);
  });

  it('finds the real mention in mixed text', () => {
    expect(bodyMentionsUser('update @workfort/auth, @workfort', 'workfort')).toBe(true);
  });

  it('keeps mentions followed by trailing punctuation', () => {
    for (const body of ['@workfort', '@workfort,', 'hi @workfort.', '@workfort:', '(@workfort)', "@workfort's", '@workfort...']) {
      expect(bodyMentionsUser(body, 'workfort'), body).toBe(true);
    }
  });

  it('escapes regex characters in usernames', () => {
    expect(bodyMentionsUser('hi @a.b', 'a.b')).toBe(true);
    expect(bodyMentionsUser('hi @axb', 'a.b')).toBe(false);
  });
});

describe('channel aliases (renamed channels)', () => {
  const channels: Channel[] = [
    { uuid: 'u1', name: 'sharkfin', public: true, member: true, aliases: ['agent-sharkfin', 'sf-old'] },
    { uuid: 'u2', name: 'general', public: true, member: true },
  ];

  it('maps lowercase aliases to canonical live names', () => {
    const map = buildChannelAliasMap(channels);
    expect(map.get('agent-sharkfin')).toBe('sharkfin');
    expect(map.get('sf-old')).toBe('sharkfin');
    expect(map.has('general')).toBe(false);
  });

  it('a live name wins over an alias of the same name', () => {
    const map = buildChannelAliasMap([
      ...channels,
      { uuid: 'u3', name: 'sf-old', public: true, member: true },
    ]);
    expect(map.has('sf-old')).toBe(false);
  });

  it('resolves #alias and #alias#seq to the canonical channel, keeping the written text', () => {
    const knownChannels = new Set(['sharkfin', 'general']);
    const segs = parseMessageSegments(
      'See #agent-sharkfin, #Agent-Sharkfin#12, #sf-old/3, #general and #nope#4',
      undefined,
      knownChannels,
      buildChannelAliasMap(channels),
    );
    expect(segs).toEqual([
      { type: 'text', value: 'See ' },
      { type: 'channel', value: 'agent-sharkfin', navigable: true, canonical: 'sharkfin' },
      { type: 'text', value: ', ' },
      { type: 'message-ref', channel: 'Agent-Sharkfin', seq: 12, label: '#Agent-Sharkfin#12', navigable: true, canonical: 'sharkfin' },
      { type: 'text', value: ', ' },
      { type: 'message-ref', channel: 'sf-old', seq: 3, label: '#sf-old/3', navigable: true, canonical: 'sharkfin' },
      { type: 'text', value: ', ' },
      { type: 'channel', value: 'general', navigable: true },
      { type: 'text', value: ' and #nope#4' },
    ]);
  });

  it('does not offer aliases in # autocomplete', () => {
    expect(filterChannels(channels, 'agent').map((c) => c.name)).toEqual([]);
  });
});
