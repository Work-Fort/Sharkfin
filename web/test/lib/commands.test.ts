// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from 'vitest';
import {
  argHint,
  buildCommandCardMetadata,
  completionColor,
  detectCommandTrigger,
  filterCommands,
  getCommandBridge,
  isShareable,
  paceColor,
  paceTarget,
  formatPaceDelta,
  formatTimeLeft,
  parseCommandCard,
  parseSlashInput,
  parseSummary,
  resultFromCard,
  shareBody,
  quotasSummary,
  resolveCommand,
  type SlashCommandDescriptor,
  type QuotasResult,
  type ArmoryApp,
  type ArmoryResult,
  appInitials,
  filterArmoryApps,
  formatVersion,
  isSafeIconUrl,
  toIsoUtc,
  windowLabel,
} from '../../src/lib/commands';

const LIST: SlashCommandDescriptor[] = [
  { name: 'quotas', description: 'LLM pool headroom', service: 'allot', serviceLabel: 'Allot' },
  { name: 'workitem', description: 'Open a work item', aliases: ['wi'], service: 'flow', serviceLabel: 'Flow', hasCompletions: true, argPlaceholder: '<id or title>' },
  { name: 'hive:docs', description: 'Search Hive docs', service: 'hive' },
  { name: 'help', description: 'List commands' },
];

afterEach(() => {
  delete (window as { __WORKFORT_COMMANDS__?: unknown }).__WORKFORT_COMMANDS__;
});

describe('argHint', () => {
  it.each([
    [{ argPlaceholder: '<id or title>' }, 'id or title'],
    [{ argPlaceholder: '[team or agent]' }, 'team or agent'],
    [{ argPlaceholder: '<repo>#<number>' }, 'repo#number'],
    [{ usage: '/agent <name or id>' }, 'name or id'],
    [{ usage: '/quotas' }, ''],
    [{}, ''],
  ])('%o is "%s"', (command, hint) => expect(argHint(command)).toBe(hint));
});

describe('getCommandBridge', () => {
  it('is undefined in standalone mode and when malformed', () => {
    expect(getCommandBridge()).toBeUndefined();
    (window as any).__WORKFORT_COMMANDS__ = { list: 1 };
    expect(getCommandBridge()).toBeUndefined();
  });
  it('returns the bridge when it has list and execute', () => {
    const b = { list: async () => [], execute: async () => ({ ok: false, code: 'x', message: '' }), subscribe: () => () => {} };
    (window as any).__WORKFORT_COMMANDS__ = b;
    expect(getCommandBridge()).toBe(b);
  });
});

describe('detectCommandTrigger', () => {
  it('only triggers at offset 0 on line 0', () => {
    expect(detectCommandTrigger('/quo', 4)).toEqual({ mode: 'command', query: 'quo', end: 4 });
    expect(detectCommandTrigger('/', 1)).toEqual({ mode: 'command', query: '', end: 1 });
    expect(detectCommandTrigger(' /quo', 5)).toBeNull();
    expect(detectCommandTrigger('hi /quo', 7)).toBeNull();
    expect(detectCommandTrigger('/quotas\nmore', 12)).toBeNull();
    expect(detectCommandTrigger('//x', 3)).toBeNull();
  });
  it('allows : in command names (namespaced /service:cmd)', () => {
    expect(detectCommandTrigger('/hive:do', 8)).toEqual({ mode: 'command', query: 'hive:do', end: 8 });
  });
  it('switches to argument mode after the first space', () => {
    expect(detectCommandTrigger('/wi ', 4)).toEqual({ mode: 'args', name: 'wi', query: '', start: 4, end: 4 });
    expect(detectCommandTrigger('/wi slash cmd', 13)).toEqual({ mode: 'args', name: 'wi', query: 'slash cmd', start: 4, end: 13 });
    // The caret back in the name: command mode on the name.
    expect(detectCommandTrigger('/wi abc', 2)).toEqual({ mode: 'command', query: 'w', end: 3 });
  });
});

describe('filterCommands', () => {
  it('matches name, alias, service and serviceLabel case-insensitively', () => {
    expect(filterCommands(LIST, '').map((m) => m.command.name)).toEqual(['quotas', 'workitem', 'hive:docs', 'help']);
    expect(filterCommands(LIST, 'QUO').map((m) => m.command.name)).toEqual(['quotas']);
    const wi = filterCommands(LIST, 'wi');
    expect(wi.map((m) => m.command.name)).toEqual(['workitem']);
    expect(wi[0].alias).toBe('wi');
    expect(filterCommands(LIST, 'allot').map((m) => m.command.name)).toEqual(['quotas']);
    expect(filterCommands(LIST, 'Flow').map((m) => m.command.name)).toEqual(['workitem']);
    expect(filterCommands(LIST, 'hive:').map((m) => m.command.name)).toEqual(['hive:docs']);
  });
  it('ranks name prefix matches first', () => {
    expect(filterCommands(LIST, 'h').map((m) => m.command.name)[0]).toBe('hive:docs');
  });
});

describe('resolveCommand', () => {
  it('resolves names and aliases', () => {
    expect(resolveCommand(LIST, 'wi')?.name).toBe('workitem');
    expect(resolveCommand(LIST, 'WorkItem')?.name).toBe('workitem');
    expect(resolveCommand(LIST, 'hive:docs')?.name).toBe('hive:docs');
    expect(resolveCommand(LIST, 'nope')).toBeUndefined();
  });
});

describe('parseSlashInput', () => {
  it('parses name, args and strips --share', () => {
    expect(parseSlashInput('/quotas')).toEqual({ name: 'quotas', args: '', share: false });
    expect(parseSlashInput('/quotas --share')).toEqual({ name: 'quotas', args: '', share: true });
    expect(parseSlashInput('/wi  wi_1234abcd  ')).toEqual({ name: 'wi', args: 'wi_1234abcd', share: false });
    expect(parseSlashInput('/allot:quotas --share claude')).toEqual({ name: 'allot:quotas', args: 'claude', share: true });
    expect(parseSlashInput('/quotas --shared')).toEqual({ name: 'quotas', args: '--shared', share: false });
    expect(parseSlashInput('hello')).toBeNull();
    expect(parseSlashInput('/ x')).toBeNull();
    expect(parseSlashInput('/path/to/file')).toBeNull();
  });
});

describe('colour mapping', () => {
  it('maps paceStatus', () => {
    expect(paceColor('idle')).toBe('default');
    expect(paceColor('under')).toBe('success');
    expect(paceColor('on')).toBe('success');
    expect(paceColor('over')).toBe('warning');
    expect(paceColor('critical')).toBe('error');
    expect(paceColor(null)).toBe('default');
  });
  it('maps completion tone', () => {
    expect(completionColor('neutral')).toBe('default');
    expect(completionColor('danger')).toBe('error');
    expect(completionColor('info')).toBe('info');
    expect(completionColor('success')).toBe('success');
    expect(completionColor('warning')).toBe('warning');
    expect(completionColor(undefined)).toBe('default');
    expect(completionColor('weird')).toBe('default');
  });
  it('paceTarget only for active windows with a finite pacePercent', () => {
    expect(paceTarget({ window: '5h', percent: 40, pacePercent: 30, active: true })).toBe(30);
    expect(paceTarget({ window: '5h', percent: 40, pacePercent: 30 })).toBe(30);
    expect(paceTarget({ window: '5h', percent: 40, pacePercent: 30, active: false })).toBeUndefined();
    expect(paceTarget({ window: '5h', percent: 40, pacePercent: null })).toBeUndefined();
    expect(paceTarget({ window: '5h', percent: 40, pacePercent: Number.NaN })).toBeUndefined();
  });
  it('formats paceDelta', () => {
    expect(formatPaceDelta(8)).toBe('+8% vs pace');
    expect(formatPaceDelta(-12.4)).toBe('-12% vs pace');
    expect(formatPaceDelta(0)).toBe('±0% vs pace');
    expect(formatPaceDelta(null)).toBe('');
    expect(formatPaceDelta(undefined)).toBe('');
  });
});

const QUOTAS: QuotasResult = {
  ok: true,
  kind: 'quotas',
  title: 'LLM quotas',
  fetchedAt: '2026-12-18T10:00:00Z',
  data: {
    pools: [
      {
        id: 'p1', provider: 'anthropic', account: 'team', stale: true,
        windows: [{ window: 'five_hour', shortLabel: '5h', percent: 42, pacePercent: 30, paceDelta: 12, paceStatus: 'over', resetsAt: Date.UTC(2026, 11, 18, 12, 0) }],
      },
    ],
  },
};

describe('sharing', () => {
  it('defaults shareable true for quotas/markdown, false for navigate and errors', () => {
    expect(isShareable(QUOTAS)).toBe(true);
    expect(isShareable({ ...QUOTAS, shareable: false })).toBe(false);
    expect(isShareable({ ok: true, kind: 'markdown', body: 'x' })).toBe(true);
    expect(isShareable({ ok: true, kind: 'navigate', route: '/x' })).toBe(false);
    expect(isShareable({ ok: true, kind: 'navigate', route: '/x', shareable: true })).toBe(false);
    expect(isShareable({ ok: false, code: 'failed', message: 'x' })).toBe(false);
  });
  it('builds a plain-text summary with UTC Z timestamps', () => {
    const s = quotasSummary(QUOTAS, Date.UTC(2026, 11, 18, 10, 0));
    expect(s).toContain('LLM quotas');
    expect(s).toContain('anthropic / team (stale)');
    expect(s).toContain('5h: 42% (pace 30%, +12% vs pace, over), resets 2026-12-18T12:00:00Z (in 2 hours)');
    expect(s).toContain('2026-12-18T10:00:00Z');
  });
  it('builds command_card metadata and parses it back', () => {
    const body = quotasSummary(QUOTAS);
    const meta = buildCommandCardMetadata('quotas', QUOTAS, body);
    expect(meta.command_card).toMatchObject({ version: 1, command: 'quotas', kind: 'quotas', title: 'LLM quotas', fetched_at: '2026-12-18T10:00:00Z', body });
    expect(meta.command_card.route).toBeUndefined();
    expect(parseCommandCard(meta)).toEqual(meta.command_card);
    expect(parseCommandCard({ command_card: { version: 1, command: 'quotas', kind: 'quotas', data: 'nope' } })).toBeNull();
    expect(parseCommandCard({ command_card: { version: 1, command: 'x', kind: 'markdown', body: 5 } })).toBeNull();
    expect(parseCommandCard({ command_card: { version: 1, command: 'x', kind: 'markdown', body: 'ok' } })).not.toBeNull();
    expect(parseCommandCard({ command_card: 'x' })).toBeNull();
    expect(parseCommandCard(undefined)).toBeNull();
  });
});

describe('toIsoUtc', () => {
  it('formats epoch ms and ISO strings as UTC Z', () => {
    expect(toIsoUtc(Date.UTC(2026, 11, 18, 12, 0))).toBe('2026-12-18T12:00:00Z');
    expect(toIsoUtc('2026-12-21T00:00:00Z')).toBe('2026-12-21T00:00:00Z');
  });
  it('returns empty for missing, zero, negative and non-finite epochs (no 1970 dates)', () => {
    for (const v of [0, -1, NaN, Infinity, -Infinity, null, undefined, '', 'nope']) {
      expect(toIsoUtc(v as number | string | null | undefined)).toBe('');
    }
  });
});

describe('/quotas idle Antigravity windows', () => {
  const AGY: QuotasResult = {
    ok: true,
    kind: 'quotas',
    title: 'LLM quotas',
    data: {
      pools: [
        {
          id: 'agy', provider: 'antigravity', account: 'kaz',
          windows: [
            { window: 'agy.gemini.weekly', label: 'Gemini weekly', percent: 20, pacePercent: 40, paceDelta: -20, paceStatus: 'under', active: true, resetsAt: Date.UTC(2026, 11, 21, 0, 0) },
            { window: 'agy.other.weekly', label: 'Other weekly', percent: 0, remaining: 100, pacePercent: null, paceStatus: 'idle', active: false, resetsAt: 0 },
            { window: 'agy.other.5h', percent: 0, remaining: 100, pacePercent: null, paceStatus: 'idle', active: false, resetsAt: 0 },
          ],
        },
      ],
    },
  };
  it('labels idle windows cleanly and omits bogus epoch resets from the summary', () => {
    const s = quotasSummary(AGY, Date.UTC(2026, 11, 20, 0, 0));
    expect(s).toContain('- Gemini weekly: 20% (pace 40%, -20% vs pace, under), resets 2026-12-21T00:00:00Z (in 1 day)');
    expect(s).toContain('- Other weekly: 0% (idle)\n');
    expect(s).toMatch(/- agy\.other\.5h: 0% \(idle\)$/m);
    expect(s).not.toContain('1970');
    expect(s).not.toContain('1969');
  });
});

describe('/quotas window names and resets', () => {
  const NOW = Date.UTC(2026, 11, 22, 20, 0);
  const MIN = 60_000;
  const HOUR = 60 * MIN;
  const DAY = 24 * HOUR;
  // The windows as Allot's Antigravity provider sends them.
  const ALLOT_AGY: QuotasResult = {
    ok: true,
    kind: 'quotas',
    title: 'LLM quotas',
    fetchedAt: '2026-12-22T20:00:00Z',
    data: {
      pools: [
        {
          id: 'agy', provider: 'antigravity', account: 'kaz',
          windows: [
            { window: 'agy.gemini.5h', label: 'gemini 5-hour', shortLabel: 'g-5h', percent: 30, active: true, resetsAt: NOW + 3 * HOUR + 12 * MIN },
            { window: 'agy.gemini.weekly', label: 'gemini weekly', shortLabel: 'g-wk', percent: 12, active: true, resetsAt: NOW + 6 * DAY + 23 * HOUR },
            { window: 'agy.other.5h', label: 'claude/gpt 5-hour', shortLabel: '3p-5h', percent: 0, active: false, paceStatus: 'idle', resetsAt: 0 },
            { window: 'agy.other.weekly', label: 'claude/gpt weekly', shortLabel: '3p-wk', percent: 5, active: true, resetsAt: NOW + 4 * MIN },
          ],
        },
      ],
    },
  };

  it('names windows by their full label, then the short one, then the ID', () => {
    expect(ALLOT_AGY.data.pools![0].windows!.map(windowLabel)).toEqual([
      'gemini 5-hour', 'gemini weekly', 'claude/gpt 5-hour', 'claude/gpt weekly',
    ]);
    expect(windowLabel({ window: 'x', shortLabel: '5h', percent: 0 })).toBe('5h');
    expect(windowLabel({ window: 'x', percent: 0 })).toBe('x');
  });

  it('keeps the ISO reset time in the summary and adds the time left', () => {
    expect(quotasSummary(ALLOT_AGY, NOW).split('\n').filter((l) => l.startsWith('- '))).toEqual([
      '- gemini 5-hour: 30%, resets 2026-12-22T23:12:00Z (in 3 hours 12 minutes)',
      '- gemini weekly: 12%, resets 2026-12-29T19:00:00Z (in 6 days 23 hours)',
      '- claude/gpt 5-hour: 0% (idle)',
      '- claude/gpt weekly: 5%, resets 2026-12-22T20:04:00Z (in 4 minutes)',
    ]);
    // Read after the reset: no negative time left.
    expect(quotasSummary(ALLOT_AGY, NOW + HOUR)).toContain('- claude/gpt weekly: 5%, reset 2026-12-22T20:04:00Z\n');
  });

  it.each([
    [6 * DAY + 23 * HOUR + 59 * MIN, '6 days 23 hours'],
    [DAY + HOUR, '1 day 1 hour'],
    [2 * DAY, '2 days'],
    [2 * DAY + 5 * MIN, '2 days'],
    [3 * HOUR + 12 * MIN, '3 hours 12 minutes'],
    [HOUR, '1 hour'],
    [59 * MIN + 59_000, '59 minutes'],
    [MIN, '1 minute'],
    [30_000, 'less than a minute'],
    [0, ''],
    [-HOUR, ''],
    [NaN, ''],
  ])('formats %d ms left as "%s"', (ms, text) => {
    expect(formatTimeLeft(ms)).toBe(text);
  });
});

describe('/armory results', () => {
  const ARMORY: ArmoryResult = {
    ok: true,
    kind: 'armory',
    query: '',
    categories: ['Chat'],
    storeRoute: '/forts/home/armory',
    apps: [],
  };
  it('are never shareable, even when the bridge says so', () => {
    expect(isShareable(ARMORY)).toBe(false);
    expect(isShareable({ ...ARMORY, shareable: true } as unknown as ArmoryResult)).toBe(false);
  });
  it('isSafeIconUrl allows http(s) and rooted paths only', () => {
    expect(isSafeIconUrl('https://cdn.example/icon.png')).toBe(true);
    expect(isSafeIconUrl('http://cdn.example/icon.png')).toBe(true);
    expect(isSafeIconUrl('/armory/icons/flow.svg')).toBe(true);
    for (const bad of ['javascript:alert(1)', 'data:image/png;base64,AAAA', 'blob:https://x/1', '//evil.example/x.png',
      '/x\\y', 'icon.png', '', ' https://x/y', 'https://x/ y', undefined, null, 42]) {
      expect(isSafeIconUrl(bad as unknown)).toBe(false);
    }
  });
  it('filterArmoryApps matches name, label, tagline, category, author and commands, case-insensitively', () => {
    const apps: ArmoryApp[] = [
      { id: 'flow', name: 'flow', label: 'Flow', version: '1.0.0', tagline: 'Work items', category: 'Workflow', author: 'WorkFort', license: 'Apache-2.0', status: 'installed', compatible: true, installRoute: '/i/flow', commands: [{ name: 'workitem', description: 'Open a work item' }] },
      { id: 'allot', name: 'allot', version: '0.3.0', tagline: 'LLM quotas', category: 'Ops', author: 'Kazatronics', license: 'MIT', status: 'available', compatible: true, installRoute: '/i/allot' },
    ];
    const ids = (q: string, cat?: string) => filterArmoryApps(apps, q, cat).map((a) => a.id);
    expect(ids('')).toEqual(['flow', 'allot']);
    expect(ids('FLOW')).toEqual(['flow']);
    expect(ids('quotas')).toEqual(['allot']);
    expect(ids('kazatron')).toEqual(['allot']);
    expect(ids('workit')).toEqual(['flow']);
    expect(ids('open a work')).toEqual(['flow']);
    expect(ids('ops')).toEqual(['allot']);
    expect(ids('', 'Workflow')).toEqual(['flow']);
    expect(ids('allot', 'Workflow')).toEqual([]);
    expect(ids('  ')).toEqual(['flow', 'allot']);
  });
  it('formatVersion adds one v', () => {
    expect(formatVersion('1.2.3')).toBe('v1.2.3');
    expect(formatVersion('v1.2.3')).toBe('v1.2.3');
    expect(formatVersion('V1.2.3')).toBe('V1.2.3');
    expect(formatVersion('nightly')).toBe('nightly');
    expect(formatVersion('')).toBe('');
  });
  it('appInitials makes a one- or two-letter monogram', () => {
    expect(appInitials('Flow')).toBe('F');
    expect(appInitials('show runner')).toBe('SR');
    expect(appInitials('hive-docs')).toBe('HD');
    expect(appInitials('')).toBe('?');
  });
});

const SUMMARY = {
  groups: [
    {
      title: 'Team plan', subtitle: 'Shared', stale: true,
      meters: [
        { label: 'Weekly', percent: 42.5, targetPercent: 60, detail: '17 of 40 used', tone: 'success', resetsAt: '2027-01-04T00:00:00.000Z' },
        { label: 'Daily', percent: 0, targetPercent: 100, tone: 'sparkly' },
        { label: 'Unknown', detail: '12 tokens used' },
      ],
    },
  ],
  observedAt: '2026-12-29T02:00:00Z',
  route: '/forts/home/usage?view=all#top',
};
const withMeter = (patch: object) => ({ groups: [{ title: 'G', meters: [{ label: 'M', percent: 1, ...patch }] }] });
const withGroup = (patch: object) => ({ groups: [{ title: 'G', meters: [], ...patch }] });

describe('parseSummary', () => {
  it('keeps every value, an explicit 0 included, and maps unknown tones to neutral', () => {
    expect(parseSummary(SUMMARY)).toEqual({
      groups: [
        {
          title: 'Team plan', subtitle: 'Shared', stale: true,
          meters: [
            { label: 'Weekly', percent: 42.5, targetPercent: 60, detail: '17 of 40 used', tone: 'success', resetsAt: '2027-01-04T00:00:00Z' },
            { label: 'Daily', percent: 0, targetPercent: 100, tone: 'neutral' },
            { label: 'Unknown', detail: '12 tokens used', tone: 'neutral' },
          ],
        },
      ],
      observedAt: '2026-12-29T02:00:00Z',
      route: '/forts/home/usage?view=all#top',
    });
  });

  it.each([
    ['missing', undefined],
    ['null', null],
    ['a string', 'x'],
    ['a list', []],
    ['no groups', {}],
    ['empty groups', { groups: [] }],
    ['groups not a list', { groups: {} }],
    ['a null group', { groups: [null] }],
    ['a title of the wrong type', withGroup({ title: 5 })],
    ['a stale flag of the wrong type', withGroup({ stale: 'yes' })],
    ['meters not a list', withGroup({ meters: 'x' })],
    ['a meter that is not an object', withGroup({ meters: [1] })],
    ['a label of the wrong type', withMeter({ label: {} })],
    ['control characters', withMeter({ detail: 'a\nb' })],
    ['a percentage over 100', withMeter({ percent: 100.1 })],
    ['a negative percentage', withMeter({ percent: -1 })],
    ['NaN', withMeter({ percent: NaN })],
    ['Infinity', withMeter({ percent: Infinity })],
    ['a percentage as text', withMeter({ percent: '50' })],
    ['a target out of range', withMeter({ targetPercent: 101 })],
    ['a target that is not finite', withMeter({ targetPercent: -Infinity })],
    ['a tone of the wrong type', withMeter({ tone: 1 })],
    ['a reset that is not a time', withMeter({ resetsAt: 'soon' })],
    ['a reset as a number', withMeter({ resetsAt: 1798000000000 })],
    ['an observation time that is not one', { ...SUMMARY, observedAt: '2026-13-45T00:00:00Z' }],
    ['one bad meter among good ones', { groups: [...SUMMARY.groups, ...withMeter({ percent: 200 }).groups] }],
  ])('is undefined for %s', (_name, raw) => {
    expect(parseSummary(raw)).toBeUndefined();
  });

  it.each([
    'javascript:alert(1)', 'https://evil.example/x', '//evil.example', '/a//b', '/a\\b', 'usage', '/a/../b', '/a/./b',
    '/a/%2e%2e/b', '/a%2Fb', '/a%5cb', '/a/{arg}', '/a b', 5,
  ])('is undefined with the unsafe route %s', (route) => {
    expect(parseSummary({ ...SUMMARY, route })).toBeUndefined();
  });
});

describe('sharing a summary', () => {
  const result = { ok: true, kind: 'markdown', title: 'Usage', body: '**Weekly:** 42.5%', summary: SUMMARY } as const;

  it('posts the Markdown as the body and the meters in the snapshot, and reads them back', () => {
    const body = shareBody(result);
    expect(body).toBe('**Usage**\n\n**Weekly:** 42.5%');
    const meta = JSON.parse(JSON.stringify(buildCommandCardMetadata('usage', result, body)));
    expect(meta.command_card).toEqual({
      version: 1, command: 'usage', kind: 'markdown', title: 'Usage', body: '**Weekly:** 42.5%',
      fetched_at: '2026-12-29T02:00:00Z', summary: parseSummary(SUMMARY),
    });
    const back = resultFromCard(parseCommandCard(meta)!);
    expect(back).toMatchObject({ kind: 'markdown', body: '**Weekly:** 42.5%', summary: parseSummary(SUMMARY) });
  });

  it('leaves an invalid summary out of the snapshot', () => {
    const card = buildCommandCardMetadata('usage', { ...result, summary: withMeter({ percent: 101 }) }, 'x').command_card;
    expect(card).not.toHaveProperty('summary');
    expect(card.body).toBe('**Weekly:** 42.5%');
  });
});
