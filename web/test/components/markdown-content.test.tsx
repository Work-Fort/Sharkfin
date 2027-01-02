// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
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

    const prose = el.querySelector('void-prose') as HTMLElement;
    expect(prose).toBeTruthy();
    expect(prose.hasAttribute('compact')).toBe(true);
    expect(prose.getAttribute('width')).toBe('full');
    expect(prose.querySelector('h2')?.textContent).toBe('Release');
    expect(prose.querySelectorAll('void-checkbox').length).toBe(2);
    expect(prose.querySelector('void-divider')).toBeTruthy();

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
    expect(copyBtn?.getAttribute('aria-label')).toBe('Copy code');
    expect(copyBtn.textContent).toBe('');
    expect(copyBtn.querySelector('svg')).toBeTruthy();
    copyBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await Promise.resolve();
    flush();
    expect(writeText).toHaveBeenCalledWith('sharkfin watch');
    expect(copyBtn.getAttribute('aria-label')).toBe('Copied');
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
    const imgFallbackLink = el.querySelector('void-prose a') as HTMLAnchorElement;
    expect(imgFallbackLink?.getAttribute('href')).toBe('https://example.com/x.png');
    expect(imgFallbackLink?.getAttribute('rel')).toBe('noopener noreferrer');

    const passedChunks = renderText.mock.calls.map((c) => c[0]);
    expect(passedChunks).not.toContain('@code');
    expect(passedChunks).not.toContain('fenced');
  });

  it('intercepts in-app Sharkfin/Scope permalink clicks without target=_blank while keeping external links _blank', () => {
    const onNavigateDeepLink = vi.fn();
    const sameOriginUrl = `${window.location.origin}/?channel=sharkfin&message_id=42`;
    const el = renderInto(() => (
      <MarkdownContent
        content={`See [same](${sameOriginUrl}), [rel](?channel=general&message_id=9), and [ext](https://external.example.com/docs)`}
        onNavigateDeepLink={onNavigateDeepLink}
      />
    ));

    const links = Array.from(el.querySelectorAll('void-prose a')) as HTMLAnchorElement[];
    expect(links).toHaveLength(3);
    expect(links[0].hasAttribute('target')).toBe(false);
    expect(links[1].hasAttribute('target')).toBe(false);
    expect(links[2].getAttribute('target')).toBe('_blank');

    const ev = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    links[0].dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(onNavigateDeepLink).toHaveBeenCalledWith({ channel: 'sharkfin', messageId: 42 });

    const evRel = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    links[1].dispatchEvent(evRel);
    expect(evRel.defaultPrevented).toBe(true);
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'general', messageId: 9 });
  });

  it('intercepts seq permalinks (?seq= and /c/<channel>/<seq>) as in-app deep links', () => {
    const onNavigateDeepLink = vi.fn();
    const el = renderInto(() => (
      <MarkdownContent
        content={`See [q](?channel=sharkfin&seq=42) and [path](/c/general/9)`}
        onNavigateDeepLink={onNavigateDeepLink}
      />
    ));
    const links = Array.from(el.querySelectorAll('void-prose a')) as HTMLAnchorElement[];
    expect(links).toHaveLength(2);
    links[0].dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }));
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'sharkfin', seq: 42 });
    links[1].dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }));
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'general', seq: 9 });
  });

  it('keeps the same DOM nodes when the message row is replaced with the same content', () => {
    // A reaction, prompt answer or history merge replaces the row object; the body is unchanged.
    const [row, setRow] = createSignal({ body: 'Hi **@kazw**, see #sharkfin', reactions: 0 });
    const container = renderInto(() => <MarkdownContent content={row().body} renderText={(t) => <span class="t">{t}</span>} />);
    flush();
    const p = container.querySelector('p');
    const strong = container.querySelector('strong');
    const text = container.querySelector('span.t');
    expect(p).not.toBeNull();
    setRow({ body: 'Hi **@kazw**, see #sharkfin', reactions: 1 });
    flush();
    expect(container.querySelector('p')).toBe(p);
    expect(container.querySelector('strong')).toBe(strong);
    expect(container.querySelector('span.t')).toBe(text);
    // A real edit still re-renders.
    setRow({ body: 'Changed', reactions: 1 });
    flush();
    expect(container.textContent).toContain('Changed');
  });
});
