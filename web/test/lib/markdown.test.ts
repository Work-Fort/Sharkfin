// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { parseMarkdown, sanitizeUrl } from '../../src/lib/markdown';

describe('sanitizeUrl', () => {
  it('allows http, https, and mailto URLs', () => {
    expect(sanitizeUrl('https://example.com/docs?q=1')).toBe('https://example.com/docs?q=1');
    expect(sanitizeUrl('http://localhost:8080/health')).toBe('http://localhost:8080/health');
    expect(sanitizeUrl('mailto:dev@example.com')).toBe('mailto:dev@example.com');
  });

  it('rejects javascript, vbscript, data, and control-char URLs', () => {
    expect(sanitizeUrl('javascript:alert(1)')).toBeNull();
    expect(sanitizeUrl('JAVASCRIPT:alert(1)')).toBeNull();
    expect(sanitizeUrl('data:text/html,<script>alert(1)</script>')).toBeNull();
    expect(sanitizeUrl('vbscript:msgbox(1)')).toBeNull();
    expect(sanitizeUrl('https://example.com/\nfoo')).toBeNull();
  });
});

describe('parseMarkdown', () => {
  it('parses headings only when followed by whitespace so #channels stay paragraphs', () => {
    expect(parseMarkdown('# Heading 1\n### Heading 3')).toEqual([
      { type: 'heading', level: 1, children: [{ type: 'text', value: 'Heading 1' }] },
      { type: 'heading', level: 3, children: [{ type: 'text', value: 'Heading 3' }] },
    ]);

    expect(parseMarkdown('#sharkfin status')).toEqual([
      { type: 'paragraph', children: [{ type: 'text', value: '#sharkfin status' }] },
    ]);
  });

  it('parses inline formatting without mangling snake_case identifiers', () => {
    expect(parseMarkdown('Use **bold**, *italic*, ~~old~~, and agent_sharkfin_antigravity')).toEqual([
      {
        type: 'paragraph',
        children: [
          { type: 'text', value: 'Use ' },
          { type: 'strong', children: [{ type: 'text', value: 'bold' }] },
          { type: 'text', value: ', ' },
          { type: 'em', children: [{ type: 'text', value: 'italic' }] },
          { type: 'text', value: ', ' },
          { type: 'strike', children: [{ type: 'text', value: 'old' }] },
          { type: 'text', value: ', and agent_sharkfin_antigravity' },
        ],
      },
    ]);
  });

  it('preserves literal markdown/mentions inside inline code and fenced code blocks', () => {
    const blocks = parseMarkdown('Run `@alice **not bold**`\n```ts\nconst x = "**literal** @bob #general";\n```');
    expect(blocks).toEqual([
      {
        type: 'paragraph',
        children: [
          { type: 'text', value: 'Run ' },
          { type: 'code', value: '@alice **not bold**' },
        ],
      },
      {
        type: 'code_block',
        lang: 'ts',
        code: 'const x = "**literal** @bob #general";',
      },
    ]);
  });

  it('parses single line breaks as chat breaks, links, autolinks, and images as links', () => {
    const blocks = parseMarkdown(
      'Line 1\nLine 2 [Docs](https://example.com) ![logo](https://example.com/a.png) https://workfort.dev.',
    );
    expect(blocks).toEqual([
      {
        type: 'paragraph',
        children: [
          { type: 'text', value: 'Line 1' },
          { type: 'break' },
          { type: 'text', value: 'Line 2 ' },
          { type: 'link', href: 'https://example.com', children: [{ type: 'text', value: 'Docs' }] },
          { type: 'text', value: ' ' },
          { type: 'link', href: 'https://example.com/a.png', children: [{ type: 'text', value: 'logo' }] },
          { type: 'text', value: ' ' },
          { type: 'link', href: 'https://workfort.dev', children: [{ type: 'text', value: 'https://workfort.dev' }] },
          { type: 'text', value: '.' },
        ],
      },
    ]);
  });

  it('keeps unsafe link schemes as plain text', () => {
    expect(parseMarkdown('Click [xss](javascript:alert(1))')).toEqual([
      { type: 'paragraph', children: [{ type: 'text', value: 'Click [xss](javascript:alert(1))' }] },
    ]);
  });

  it('parses blockquotes, lists, task items, horizontal rules, and GFM tables', () => {
    const md = [
      '> Quote **line**',
      '',
      '- [x] Done',
      '- [ ] Todo',
      '  1. Sub item',
      '',
      '---',
      '',
      '| Service | Status |',
      '| :--- | ---: |',
      '| sharkfin | v0.24.0 |',
    ].join('\n');

    expect(parseMarkdown(md)).toEqual([
      {
        type: 'blockquote',
        children: [
          {
            type: 'paragraph',
            children: [
              { type: 'text', value: 'Quote ' },
              { type: 'strong', children: [{ type: 'text', value: 'line' }] },
            ],
          },
        ],
      },
      {
        type: 'list',
        ordered: false,
        items: [
          { checked: true, children: [{ type: 'text', value: 'Done' }] },
          {
            checked: false,
            children: [{ type: 'text', value: 'Todo' }],
            sublists: [
              {
                type: 'list',
                ordered: true,
                items: [{ children: [{ type: 'text', value: 'Sub item' }] }],
              },
            ],
          },
        ],
      },
      { type: 'hr' },
      {
        type: 'table',
        alignments: ['left', 'right'],
        headers: [[{ type: 'text', value: 'Service' }], [{ type: 'text', value: 'Status' }]],
        rows: [[[{ type: 'text', value: 'sharkfin' }], [{ type: 'text', value: 'v0.24.0' }]]],
      },
    ]);
  });

  it('allows safe relative Sharkfin and Scope permalink URLs while rejecting arbitrary relative paths', () => {
    expect(
      parseMarkdown(
        'See [msg](?channel=sharkfin&message_id=42), [scope](/forts/main/chat?channel=sharkfin&message_id=42), and [bad](/arbitrary) [proto](//evil.example)',
      ),
    ).toEqual([
      {
        type: 'paragraph',
        children: [
          { type: 'text', value: 'See ' },
          {
            type: 'link',
            href: '?channel=sharkfin&message_id=42',
            children: [{ type: 'text', value: 'msg' }],
          },
          { type: 'text', value: ', ' },
          {
            type: 'link',
            href: '/forts/main/chat?channel=sharkfin&message_id=42',
            children: [{ type: 'text', value: 'scope' }],
          },
          { type: 'text', value: ', and [bad](/arbitrary) [proto](//evil.example)' },
        ],
      },
    ]);
  });

  it('allows seq permalinks (?seq=, /c/<channel>/<seq>, Scope /chat/c/...) as safe relative URLs', () => {
    expect(sanitizeUrl('?channel=sharkfin&seq=42')).toBe('?channel=sharkfin&seq=42');
    expect(sanitizeUrl('/c/sharkfin/42')).toBe('/c/sharkfin/42');
    expect(sanitizeUrl('/c/sharkfin')).toBe('/c/sharkfin');
    expect(sanitizeUrl('/forts/main/chat/c/sharkfin/42')).toBe('/forts/main/chat/c/sharkfin/42');
    expect(sanitizeUrl('/c/sharkfin/42/extra')).toBeNull();
    expect(sanitizeUrl('/cats')).toBeNull();
  });
});
