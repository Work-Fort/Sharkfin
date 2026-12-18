// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it } from 'vitest';
import {
  buildCommandCardMetadata,
  completionColor,
  detectCommandTrigger,
  filterCommands,
  getCommandBridge,
  isShareable,
  paceColor,
  paceTarget,
  formatPaceDelta,
  parseCommandCard,
  parseSlashInput,
  quotasSummary,
  resolveCommand,
  type SlashCommandDescriptor,
  type QuotasResult,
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
    expect(paceColor('on')).toBe('info');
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
    const s = quotasSummary(QUOTAS);
    expect(s).toContain('LLM quotas');
    expect(s).toContain('anthropic / team (stale)');
    expect(s).toContain('5h: 42% (pace 30%, +12% vs pace, over), resets 2026-12-18T12:00:00Z');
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
