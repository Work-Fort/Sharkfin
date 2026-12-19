// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';

// jsdom has no layout, so Mermaid itself is never drawn here; the browser specs cover the diagram.
const loads = vi.hoisted(() => ({ count: 0 }));
vi.mock('@voidable/mermaid', () => {
  loads.count++;
  return { VoidMermaid: class {} };
});
vi.mock('@voidable/mermaid/styles.css', () => ({}));

import { MarkdownContent } from '../../src/components/markdown-content';
import { MermaidBlock, loadMermaid } from '../../src/components/mermaid-block';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.append(container);
  disposers.push(() => container.remove());
  disposers.push(render(component, container));
  return container;
}

const FLOW = 'flowchart LR\n  A[Visit] --> B[Log in]';

describe('MermaidBlock', () => {
  afterEach(() => {
    while (disposers.length > 0) disposers.pop()?.();
  });

  it('routes a fenced mermaid block to <void-mermaid> and keeps other fences on CodeBlock', () => {
    const content = ['```mermaid', FLOW, '```', '', '```Mermaid ', 'graph TD; X-->Y', '```', '', '```bash', 'sharkfin watch', '```'].join('\n');
    const el = renderInto(() => <MarkdownContent content={content} />);

    const diagrams = el.querySelectorAll('void-mermaid');
    expect(diagrams.length).toBe(2);
    const first = diagrams[0] as HTMLElement;
    expect(first.classList.contains('void-md__mermaid')).toBe(true);
    // Native Voidable markup, with no card around it.
    expect(first.closest('void-card')).toBeNull();
    expect(first.querySelector(':scope > void-mermaid-source-trigger > button[type="button"]')).toBeTruthy();
    expect(first.querySelector(':scope > void-mermaid-copy > button[type="button"]')).toBeTruthy();
    expect(first.querySelector(':scope > pre > code')?.textContent).toBe(FLOW);

    const codeBlocks = el.querySelectorAll('.void-code-block');
    expect(codeBlocks.length).toBe(1);
    expect(codeBlocks[0].querySelector('code')?.textContent).toBe('sharkfin watch');
  });

  it('updates the source in place without removing nodes the element added', () => {
    const [code, setCode] = createSignal(FLOW);
    const el = renderInto(() => <MermaidBlock code={code()} />);
    const host = el.querySelector('void-mermaid') as HTMLElement;
    // Stand-in for the diagram node <void-mermaid> appends itself.
    const own = document.createElement('div');
    own.setAttribute('data-void-mermaid', 'diagram');
    host.append(own);

    setCode('flowchart TD\n  C --> D');
    flush();

    expect(el.querySelector('void-mermaid')).toBe(host);
    expect(host.querySelector(':scope > pre > code')?.textContent).toBe('flowchart TD\n  C --> D');
    expect(own.parentElement).toBe(host);
    expect(host.querySelectorAll(':scope > pre').length).toBe(1);
  });

  it('loads @voidable/mermaid once and retries after a failed load', async () => {
    await loadMermaid();
    renderInto(() => <MermaidBlock code={FLOW} />);
    renderInto(() => <MermaidBlock code={FLOW} />);
    await loadMermaid();
    expect(loads.count).toBe(1);

    // A failed chunk load is forgotten, so the next diagram tries again.
    vi.resetModules();
    vi.doMock('@voidable/mermaid', () => {
      throw new Error('chunk failed');
    });
    const fresh = await import('../../src/components/mermaid-block');
    await expect(fresh.loadMermaid()).rejects.toThrow();
    vi.resetModules();
    vi.doMock('@voidable/mermaid', () => ({ VoidMermaid: class {} }));
    await expect(fresh.loadMermaid()).resolves.toBeTruthy();
  });
});
