// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, afterEach } from 'vitest';
import { render } from 'solid-js/web';
import { MarkdownDocument } from '../../src/components/document-viewer';
import { flushPromises } from '../helpers';

const disposers: Array<() => void> = [];
afterEach(() => {
  while (disposers.length > 0) disposers.pop()!();
});

function renderInto(component: () => any) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const dispose = render(component, container);
  disposers.push(() => {
    dispose();
    container.remove();
  });
  return container;
}

const TEXT = '# Release notes\n\nSee **bold** and <b>raw html</b> <img src=x onerror="alert(1)">\n';

describe('MarkdownDocument', () => {
  it('renders the Markdown, and shows the source as plain text when switched to Raw', async () => {
    const el = renderInto(() => <MarkdownDocument text={TEXT} />);
    expect(el.querySelector('h1')?.textContent).toBe('Release notes');
    expect(el.querySelector('strong')?.textContent).toBe('bold');
    // HTML in Markdown is never markup.
    expect(el.querySelector('b, img')).toBeNull();

    const toggle = el.querySelector('void-segmented-control') as HTMLElement & { value: string };
    expect(toggle.value).toBe('rendered');
    toggle.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'raw' }, bubbles: true }));
    await flushPromises();

    const raw = el.querySelector('pre.sf-doc-raw')!;
    expect(raw).not.toBeNull();
    expect(raw.textContent).toBe(TEXT);
    expect(raw.children).toHaveLength(0);
    expect(el.querySelector('h1, strong, b, img')).toBeNull();

    toggle.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'rendered' }, bubbles: true }));
    await flushPromises();
    expect(el.querySelector('h1')?.textContent).toBe('Release notes');
    expect(el.querySelector('pre.sf-doc-raw')).toBeNull();
  });
});
