// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';

// The colours are covered by the browser spec; here only whether the highlighter is asked for.
const loads = vi.hoisted(() => ({ count: 0 }));
vi.mock('@voidable/highlight', () => {
  loads.count++;
  return {};
});
vi.mock('@voidable/highlight/styles.css', () => ({}));

import { MarkdownContent } from '../../src/components/markdown-content';
import { CodeBlock } from '../../src/components/code-block';

/** What the host page has registered. Real registrations can't be undone, so the lookup is replaced. */
let registered: Record<string, CustomElementConstructor> = {};
class Code extends HTMLElement {}
class OldDiff extends HTMLElement {}
class Diff extends HTMLElement {
  collapsible = false;
}
Object.defineProperty(Diff.prototype, 'collapsible', { value: false, writable: true });

const disposers: Array<() => void> = [];
function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.append(container);
  disposers.push(() => container.remove());
  disposers.push(render(component, container));
  return container;
}

const fence = (info: string, code: string) => '```' + info + '\n' + code + '\n```';
const PATCH = '--- a/web/a.ts\n+++ b/web/a.ts\n@@ -9,2 +9,2 @@\n const a = 1;\n-let b;\n+let c;';

const writeText = vi.fn(async (_: string) => {});

beforeEach(() => {
  registered = { 'void-code': Code, 'void-diff': Diff };
  vi.spyOn(customElements, 'get').mockImplementation((name) => registered[name]);
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
});
afterEach(() => {
  while (disposers.length > 0) disposers.pop()?.();
  vi.restoreAllMocks();
  writeText.mockClear();
});

describe('CodeBlock', () => {
  it('draws a fence as <void-code> with its language, title and copy part', () => {
    const el = renderInto(() => <MarkdownContent content={fence('ts title="a.ts"', 'const a = 1;')} />);
    const block = el.querySelector('void-code')!;
    expect((block as unknown as { language: string }).language).toBe('ts');
    expect(block.querySelector(':scope > void-code-title')?.textContent).toBe('ts');
    expect(block.querySelector(':scope > void-code-copy > button[type="button"]')).toBeTruthy();
    expect(block.querySelector(':scope > pre > code')?.textContent).toBe('const a = 1;');
    expect(el.querySelector('void-card')).toBeNull();
  });

  it('has no title without a language, and limits its height on request', () => {
    const el = renderInto(() => <CodeBlock code="x" maxHeight="10rem" />);
    expect(el.querySelector('void-code-title')).toBeNull();
    expect((el.querySelector('void-code') as unknown as { language?: string }).language).toBeUndefined();
    expect((el.querySelector('pre') as HTMLElement).style.maxHeight).toBe('10rem');
  });

  it('writes changed code into the text node the highlighter holds', () => {
    const [code, setCode] = createSignal('one');
    const el = renderInto(() => <CodeBlock code={code()} language="sh" />);
    const text = el.querySelector('pre > code')!.firstChild!;
    setCode('two');
    flush();
    expect(el.querySelector('pre > code')!.firstChild).toBe(text);
    expect(text.textContent).toBe('two');
  });

  it('falls back to the card, and leaves the highlighter alone, on a host without <void-code>', async () => {
    registered = {};
    const before = loads.count;
    vi.resetModules();
    const fresh = await import('../../src/components/markdown-content');
    const el = renderInto(() => <fresh.MarkdownContent content={fence('sh', 'ls') + '\n\n' + fence('diff', PATCH)} />);
    expect(el.querySelector('void-code, void-diff')).toBeNull();
    const cards = el.querySelectorAll('void-card.void-code-block');
    expect(cards.length).toBe(2);
    expect(cards[1]!.querySelector('code')?.textContent).toBe(PATCH);
    await new Promise((r) => setTimeout(r, 20));
    expect(loads.count).toBe(before);
  });
});

describe('DiffBlock', () => {
  it('draws diff and patch fences as <void-diff>', () => {
    const el = renderInto(() => <MarkdownContent content={fence('diff', PATCH) + '\n\n' + fence('Patch', '-a\n+b')} />);
    const [named, loose] = [...el.querySelectorAll('void-diff')];
    expect(named!.querySelector('void-diff-title')?.textContent).toBe('web/a.ts');
    expect(named!.hasAttribute('line-numbers') || (named as unknown as { lineNumbers: boolean }).lineNumbers).toBe(true);
    expect((named as HTMLElement).style.getPropertyValue('--void-diff-number-width')).toBe('2ch');
    expect(named!.querySelector('void-diff-header')?.textContent).toBe('@@ -9,2 +9,2 @@');
    expect(
      [...named!.querySelectorAll('void-diff-line')].map((l) => [l.getAttribute('kind'), l.getAttribute('old'), l.getAttribute('new'), l.textContent]),
    ).toEqual([
      ['context', '9', '9', 'const a = 1;'],
      ['del', '10', null, 'let b;'],
      ['add', null, '10', 'let c;'],
    ]);
    expect(loose!.querySelector('void-diff-title')?.textContent).toBe('Patch');
    expect(loose!.hasAttribute('line-numbers')).toBe(false);
    expect(loose!.querySelector('void-diff-header')).toBeNull();
  });

  it('copies the patch as written, and a patch of several files at once', async () => {
    const second = PATCH.replaceAll('a.ts', 'b.ts');
    const el = renderInto(() => <MarkdownContent content={fence('diff', `${PATCH}\n${second}`)} />);
    const buttons = [...el.querySelectorAll('void-button')] as HTMLElement[];
    expect(buttons.map((b) => b.getAttribute('aria-label'))).toEqual(['Copy all', 'Copy', 'Copy']);
    // Only the button for the whole patch has words; a file's has the icon of a code block's.
    expect(buttons.map((b) => b.textContent)).toEqual(['Copy all', '', '']);
    expect(buttons.map((b) => b.querySelectorAll('svg').length)).toEqual([0, 1, 1]);
    for (const b of buttons) b.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await Promise.resolve();
    flush();
    expect(writeText.mock.calls.map(([text]) => text)).toEqual([`${PATCH}\n${second}`, PATCH, second]);
    expect(buttons[0]!.textContent).toBe('Copied');
    expect(buttons[2]!.getAttribute('aria-label')).toBe('Copied');
  });

  it('shows text that is not a diff, and any diff on an older host, as code', () => {
    const text = 'func main() {\n-a\n+b\n}';
    const el = renderInto(() => <MarkdownContent content={fence('diff', text)} />);
    expect(el.querySelector('void-diff')).toBeNull();
    expect(el.querySelector('void-code pre > code')?.textContent).toBe(text);

    registered['void-diff'] = OldDiff;
    const old = renderInto(() => <MarkdownContent content={fence('diff', PATCH)} />);
    expect(old.querySelector('void-diff')).toBeNull();
    expect((old.querySelector('void-code') as unknown as { language: string }).language).toBe('diff');
    expect(old.querySelector('void-code pre > code')?.textContent).toBe(PATCH);
  });
});

describe('loadHighlight', () => {
  it('loads once, and tries again after a failure', async () => {
    vi.resetModules();
    const { loadHighlight } = await import('../../src/lib/highlight');
    const first = loadHighlight();
    expect(loadHighlight()).toBe(first);
    await first;

    vi.resetModules();
    vi.doMock('@voidable/highlight', () => {
      throw new Error('chunk failed');
    });
    const fresh = await import('../../src/lib/highlight');
    await expect(fresh.loadHighlight()).rejects.toThrow();
    vi.resetModules();
    vi.doMock('@voidable/highlight', () => ({}));
    await expect(fresh.loadHighlight()).resolves.toBeTruthy();
  });
});
