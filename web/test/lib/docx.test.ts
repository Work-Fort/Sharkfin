// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { join } from 'path';
import { convertDocx, sanitizeDocxHtml } from '../../src/lib/docx';

const fixture = (name: string) => {
  const b = readFileSync(join(__dirname, '..', 'e2e', 'fixtures', name));
  return b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength) as ArrayBuffer;
};

function parse(html: string): HTMLElement {
  const div = document.createElement('div');
  div.innerHTML = html;
  return div;
}

/** Everything a document may not carry into the page. */
function expectInert(root: HTMLElement): void {
  expect(root.querySelectorAll('script, style, iframe, object, embed, form, link, meta, base, svg, math')).toHaveLength(0);
  for (const el of root.querySelectorAll('*')) {
    for (const attr of el.attributes) {
      expect(attr.name.startsWith('on'), `${el.localName} ${attr.name}`).toBe(false);
      expect(attr.name, el.localName).not.toBe('style');
    }
  }
  for (const a of root.querySelectorAll('a')) {
    expect(a.getAttribute('href') ?? '').not.toMatch(/^\s*(javascript|vbscript|data):/i);
  }
}

describe('sanitizeDocxHtml', () => {
  it('removes scripts, styles, frames and event handlers', () => {
    const out = parse(
      sanitizeDocxHtml(
        '<h1 onclick="alert(1)" style="color:red">Plan</h1><script>alert(1)</script><style>p{}</style>' +
          '<iframe src="https://evil.test"></iframe><img src="x" onerror="alert(1)"><svg><script>alert(1)</script></svg>' +
          '<p onmouseover="alert(1)">Text<form action="/x"><input></form></p>',
      ),
    );
    expectInert(out);
    expect(out.querySelector('h1')?.textContent).toBe('Plan');
    expect(out.textContent).toContain('Text');
  });

  it('drops javascript: links, and opens the rest in a new tab without an opener', () => {
    const out = parse(
      sanitizeDocxHtml('<a href="javascript:alert(1)">bad</a><a href=" JaVaScRiPt:alert(1)">bad2</a><a href="https://example.com/x">good</a>'),
    );
    expectInert(out);
    const good = out.querySelector('a[href="https://example.com/x"]')!;
    expect(good.getAttribute('target')).toBe('_blank');
    expect(good.getAttribute('rel')).toBe('noopener noreferrer');
    expect(out.textContent).toContain('bad');
  });

  it('keeps embedded pictures as data or blob URLs, and no others', () => {
    const out = parse(
      sanitizeDocxHtml(
        '<img src="data:image/png;base64,iVBORw0KGgo=" alt="dot"><img src="https://tracker.test/p.gif" alt="t"><img src="blob:http://h/1" alt="b">' +
          '<img src="data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=" alt="svg">',
      ),
    );
    const srcs = [...out.querySelectorAll('img')].map((i) => i.getAttribute('src'));
    expect(srcs).toContain('data:image/png;base64,iVBORw0KGgo=');
    expect(srcs).toContain('blob:http://h/1');
    expect(srcs.some((s) => s?.startsWith('https:'))).toBe(false);
    expect(srcs.some((s) => s?.startsWith('data:image/svg'))).toBe(false);
  });
});

describe('convertDocx', () => {
  it('turns a Word file into clean, semantic HTML', async () => {
    const out = parse(await convertDocx(fixture('plan.docx')));
    expectInert(out);
    expect(out.querySelector('h1')?.textContent).toBe('Quarterly plan');
    expect(out.querySelector('table')).not.toBeNull();
    // The document's javascript: link is gone; its text stays.
    expect(out.textContent).toContain('Click me');
    const link = out.querySelector('a[href="https://example.com/plan"]')!;
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    // Text that looks like a tag stays text.
    expect(out.textContent).toContain('<script>alert(1)</script> stays text');
    const img = out.querySelector('img')!;
    expect(img.getAttribute('src')).toMatch(/^data:image\/png;base64,/);
    expect(img.getAttribute('alt')).toBe('A blue dot');
  });

  it('fails on a file that is not a Word document', async () => {
    await expect(convertDocx(fixture('broken.docx'))).rejects.toThrow();
  });
});
