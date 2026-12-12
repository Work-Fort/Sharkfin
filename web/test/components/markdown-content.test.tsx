// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'solid-js/web';
import { MarkdownContent } from '../../src/components/markdown-content';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('MarkdownContent', () => {
  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  it('renders Voidable code card with copy button, table, divider, and task checkboxes', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const content = [
      '## Release',
      '',
      '- [x] Build binary',
      '- [ ] Verify image',
      '',
      '---',
      '',
      '| Arch | Status |',
      '| :--- | ---: |',
      '| arm64 | ok |',
      '',
      '```bash',
      'sharkfin watch',
      '```',
    ].join('\n');

    const el = renderInto(() => <MarkdownContent content={content} />);

    expect(el.querySelector('h2.void-md__heading--2')?.textContent).toBe('Release');
    expect(el.querySelectorAll('void-checkbox').length).toBe(2);
    expect(el.querySelector('void-divider')).toBeTruthy();

    const tableWrap = el.querySelector('void-table');
    expect(tableWrap?.getAttribute('aria-label')).toBe('Formatted table');
    expect(tableWrap?.querySelector('th[data-align="end"]')?.textContent).toBe('Status');
    expect(tableWrap?.querySelector('td')?.textContent).toBe('arm64');

    const codeCard = el.querySelector('void-card.void-code-block');
    expect(codeCard).toBeTruthy();
    expect(codeCard?.querySelector('.void-code-block__lang')?.textContent).toBe('bash');
    expect(codeCard?.querySelector('void-scroll-area')?.getAttribute('orientation')).toBe('horizontal');
    expect(codeCard?.querySelector('pre code')?.textContent).toBe('sharkfin watch');

    const copyBtn = codeCard?.querySelector('void-button') as HTMLElement;
    expect(copyBtn?.textContent).toBe('Copy');
    copyBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await Promise.resolve();
    expect(writeText).toHaveBeenCalledWith('sharkfin watch');
    expect(copyBtn.textContent).toBe('Copied');
  });

  it('never calls renderText for inline code or fenced code blocks and strips raw HTML/images', () => {
    const renderText = vi.fn((t: string) => <span class="custom-text">{t}</span>);
    const el = renderInto(() => (
      <MarkdownContent
        content={'Hello `@code` <script>evil()</script> ![alt](https://example.com/x.png)\n```\nfenced\n```'}
        renderText={renderText}
      />
    ));

    expect(el.querySelector('script')).toBeFalsy();
    expect(el.querySelector('img')).toBeFalsy();
    expect(el.textContent).toContain('<script>evil()</script>');
    const imgFallbackLink = el.querySelector('a.void-md__link') as HTMLAnchorElement;
    expect(imgFallbackLink?.getAttribute('href')).toBe('https://example.com/x.png');
    expect(imgFallbackLink?.getAttribute('rel')).toBe('noopener noreferrer');

    const passedChunks = renderText.mock.calls.map((c) => c[0]);
    expect(passedChunks).not.toContain('@code');
    expect(passedChunks).not.toContain('fenced');
  });
});
