// SPDX-License-Identifier: Apache-2.0
// Slash commands in the composer through Scope's command bridge (#workfort#1416).
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import { COMPLETION_DEBOUNCE_MS, InputBar } from '../../src/components/input-bar';
import { resetDrafts } from '../../src/lib/drafts';
import type { SlashCommandCompletion, SlashCommandDescriptor } from '../../src/lib/commands';

const disposers: Array<() => void> = [];

const COMMANDS: SlashCommandDescriptor[] = [
  { name: 'quotas', description: 'LLM pool headroom', service: 'allot', serviceLabel: 'Allot' },
  { name: 'workitem', description: 'Open a work item', aliases: ['wi'], service: 'flow', serviceLabel: 'Flow', hasCompletions: true, argPlaceholder: '<id or title>' },
  { name: 'hive:docs', description: 'Search Hive docs', service: 'hive' },
];

const COMPLETIONS: SlashCommandCompletion[] = [
  { id: 'wi_1234abcd', label: 'feat(web): slash commands', subtitle: 'sharkfin-sdlc', badge: 'Review', tone: 'warning' },
  { id: 'wi_99999999', label: 'fix: thing', badge: 'Done', tone: 'neutral' },
];

type Compose = HTMLElement & { value?: string; open?: boolean };

function setup(opts: { bridge?: boolean; complete?: (name: string, q: string, ctx: { signal?: AbortSignal }) => Promise<SlashCommandCompletion[]> } = {}) {
  if (opts.bridge !== false) {
    (window as any).__WORKFORT_COMMANDS__ = { list: async () => COMMANDS, subscribe: () => () => {}, execute: async () => ({ ok: true, kind: 'navigate', route: '/' }) };
  }
  const onSend = vi.fn();
  const onCommand = vi.fn(async () => ({ ok: true, kind: 'navigate', route: '/x' }));
  const complete = vi.fn(opts.complete ?? (async () => COMPLETIONS));
  const [channel, setChannel] = createSignal('general');
  const container = document.createElement('div');
  disposers.push(
    render(
      () => (
        <InputBar
          channel={channel()}
          onSend={onSend}
          commands={COMMANDS}
          onCommand={onCommand}
          completeCommand={complete}
        />
      ),
      container,
    ),
  );
  // Looked up each time: every channel has its own element.
  const composeNow = () => container.querySelector('void-compose-input') as Compose;
  const type = (value: string) => {
    const compose = composeNow();
    compose.value = value;
    compose.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value, composing: false } }));
    flush();
  };
  const options = () => [...composeNow().querySelectorAll('void-compose-input-suggestions void-option')] as HTMLElement[];
  const isOpen = () => Boolean(composeNow().open) || composeNow().hasAttribute('open');
  const pick = (value: string) => {
    const compose = composeNow();
    compose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'select' } }));
    compose.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value } }));
    flush();
  };
  const submit = (value: string) => {
    composeNow().dispatchEvent(new CustomEvent('void-submit', { bubbles: true, cancelable: true, detail: { value } }));
    flush();
  };
  return { compose: composeNow(), type, options, isOpen, pick, submit, onSend, onCommand, complete, setChannel };
}

describe('InputBar slash commands', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    resetDrafts();
  });
  afterEach(() => {
    while (disposers.length) disposers.pop()?.();
    delete (window as any).__WORKFORT_COMMANDS__;
    vi.useRealTimers();
  });

  it('does nothing in standalone mode (no bridge): / is plain text', () => {
    const t = setup({ bridge: false });
    t.type('/quo');
    expect(t.isOpen()).toBe(false);
    t.submit('/quotas');
    expect(t.onCommand).not.toHaveBeenCalled();
    expect(t.onSend).toHaveBeenCalledWith('/quotas');
  });

  it('lists commands with app tile and name, alias, and an argument hint without brackets', () => {
    const t = setup();
    t.type('/');
    expect(t.isOpen()).toBe(true);
    const opts = t.options();
    expect(opts.map((o) => o.getAttribute('label') ?? (o as any).label)).toEqual(['/quotas', '/workitem', '/hive:docs']);
    expect(opts[0].querySelector('.sf-autocomplete__name')?.textContent).toBe('/quotas');
    expect(opts[0].querySelector('.sf-command-card-tile')?.textContent).toBe('A');
    expect(opts[0].querySelector('.sf-slash__desc')?.textContent).toBe('LLM pool headroom');
    expect(opts[0].querySelector('.sf-slash__app')?.textContent).toBe('Allot');
    expect(opts[0].querySelector('.sf-autocomplete__arg')).toBeNull();
    expect(opts[2].querySelector('.sf-slash__app')?.textContent).toBe('hive');

    t.type('/wi');
    const wi = t.options();
    expect(wi).toHaveLength(1);
    expect(wi[0].querySelector('.sf-autocomplete__alias')?.textContent).toBe('/wi');
    expect(wi[0].querySelector('.sf-autocomplete__arg')?.textContent).toBe('id or title');

    t.type('/allot');
    expect(t.options().map((o) => o.getAttribute('value') ?? (o as any).value)).toEqual(['quotas']);
    t.type('/hive:');
    expect(t.options().map((o) => o.getAttribute('value') ?? (o as any).value)).toEqual(['hive:docs']);
    // Not at offset 0: no command list.
    t.type('hey /quo');
    expect(t.isOpen()).toBe(false);
  });

  it('Enter on /cmd args runs it (with --share parsed), never posts', () => {
    const t = setup();
    t.submit('/quotas --share');
    expect(t.onCommand).toHaveBeenCalledWith('quotas', '', true);
    t.submit('/hive:docs naming');
    expect(t.onCommand).toHaveBeenLastCalledWith('hive:docs', 'naming', false);
    t.submit('/wi wi_1234abcd');
    expect(t.onCommand).toHaveBeenLastCalledWith('workitem', 'wi_1234abcd', false);
    expect(t.onSend).not.toHaveBeenCalled();
    // Unknown commands are sent as text.
    t.submit('/shrug');
    expect(t.onSend).toHaveBeenCalledWith('/shrug');
  });

  it('picking a no-arg command runs it; picking a completing command inserts it and fetches recent items', async () => {
    const t = setup();
    t.type('/quo');
    t.pick('quotas');
    expect(t.onCommand).toHaveBeenCalledWith('quotas', '', false);

    t.type('/wo');
    t.pick('workitem');
    expect(t.compose.value).toBe('/workitem ');
    expect(t.complete).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    expect(t.complete).toHaveBeenCalledWith('workitem', '', expect.objectContaining({ channel: 'general' }));
  });

  it('debounces /wi completions, aborts on each keystroke, and renders tone badges', async () => {
    const signals: AbortSignal[] = [];
    const t = setup({
      complete: (_n, _q, ctx) => {
        signals.push(ctx.signal!);
        return new Promise((resolve, reject) => {
          const timer = setTimeout(() => resolve(COMPLETIONS), 50);
          ctx.signal?.addEventListener('abort', () => {
            clearTimeout(timer);
            reject(new DOMException('aborted', 'AbortError'));
          });
        });
      },
    });
    t.type('/wi s');
    t.type('/wi sl');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS - 10);
    expect(t.complete).not.toHaveBeenCalled();
    t.type('/wi sla');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    expect(t.complete).toHaveBeenCalledTimes(1);
    expect(t.complete).toHaveBeenLastCalledWith('workitem', 'sla', expect.anything());
    // A keystroke while the request is in flight aborts it.
    t.type('/wi slas');
    expect(signals[0].aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS + 60);
    flush();
    expect(signals[1].aborted).toBe(false);
    const opts = t.options();
    expect(opts).toHaveLength(2);
    expect(opts[0].querySelector('.sf-autocomplete__name')?.textContent).toBe('feat(web): slash commands');
    expect(opts[0].querySelector('.sf-autocomplete__desc')?.textContent).toBe('sharkfin-sdlc');
    expect(opts[0].querySelector('void-badge')?.getAttribute('color')).toBe('warning');
    expect(opts[1].querySelector('void-badge')?.getAttribute('color')).toBe('default');

    // Picking runs the command with the item's id and clears the composer.
    t.pick('wi_1234abcd');
    expect(t.onCommand).toHaveBeenCalledWith('workitem', 'wi_1234abcd', false);
    expect(t.compose.value ?? '').toBe('');
    expect(t.isOpen()).toBe(false);
  });

  it('aborts in-flight completions on close and on channel switch', async () => {
    const signals: AbortSignal[] = [];
    const t = setup({
      complete: (_n, _q, ctx) => {
        signals.push(ctx.signal!);
        return new Promise(() => {});
      },
    });
    t.type('/wi a');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    expect(signals).toHaveLength(1);
    t.setChannel('other');
    flush();
    expect(signals[0].aborted).toBe(true);

    t.type('/wi b');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    expect(signals).toHaveLength(2);
    // The list isn't open (nothing loaded), so close is handled by the cleared trigger on submit.
    t.submit('/wi b');
    expect(signals[1].aborted).toBe(true);
  });

  it('aborts on popover close (escape) once completions show', async () => {
    const signals: AbortSignal[] = [];
    let calls = 0;
    const t = setup({
      complete: (_n, _q, ctx) => {
        signals.push(ctx.signal!);
        return ++calls === 1 ? Promise.resolve(COMPLETIONS) : new Promise(() => {});
      },
    });
    t.type('/wi a');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    flush();
    expect(t.isOpen()).toBe(true);
    t.type('/wi ab');
    await vi.advanceTimersByTimeAsync(COMPLETION_DEBOUNCE_MS);
    expect(signals).toHaveLength(2);
    t.compose.dispatchEvent(new CustomEvent('void-close', { bubbles: true, detail: { reason: 'escape' } }));
    flush();
    expect(signals[1].aborted).toBe(true);
  });
});
