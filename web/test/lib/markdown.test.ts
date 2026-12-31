// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { MARKDOWN_CACHE_SIZE, flattenBlocks, parseMarkdown, sanitizeUrl } from '../../src/lib/markdown';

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

  describe('CommonMark list continuation (#sharkfin#2154)', () => {
    const t = (value: string) => ({ type: 'text', value });

    it('strips the item content width from indented fenced code under "1. " (3 spaces)', () => {
      const md = ['1. Reboot:', '   ```sh', '   sudo reboot', '', '     echo inner', '   ```', '2. Next'].join('\n');
      expect(parseMarkdown(md)).toEqual([
        {
          type: 'list',
          ordered: true,
          items: [
            {
              children: [t('Reboot:')],
              sublists: [{ type: 'code_block', lang: 'sh', code: 'sudo reboot\n\n  echo inner' }],
            },
            { children: [t('Next')] },
          ],
        },
      ]);
    });

    it('strips the item content width from indented fenced code under "10. " (4 spaces)', () => {
      const md = ['10. Run:', '    ```sh', '    make test', '', '      --verbose', '    ```', '11. Done'].join('\n');
      expect(parseMarkdown(md)).toEqual([
        {
          type: 'list',
          ordered: true,
          start: 10,
          items: [
            {
              children: [t('Run:')],
              sublists: [{ type: 'code_block', lang: 'sh', code: 'make test\n\n  --verbose' }],
            },
            { children: [t('Done')] },
          ],
        },
      ]);
    });

    it('keeps a lazy column-0 continuation in the item paragraph with a soft break', () => {
      expect(parseMarkdown('1. a\nlazy\n2. b')).toEqual([
        {
          type: 'list',
          ordered: true,
          items: [{ children: [t('a'), { type: 'break' }, t('lazy')] }, { children: [t('b')] }],
        },
      ]);
    });

    it('keeps an indented continuation without a blank line in the item paragraph', () => {
      expect(parseMarkdown('2. x\n   *(y)*')).toEqual([
        {
          type: 'list',
          ordered: true,
          start: 2,
          items: [{ children: [t('x'), { type: 'break' }, { type: 'em', children: [t('(y)')] }] }],
        },
      ]);
    });

    it('nests a blank-line-separated indented paragraph without leading spaces', () => {
      expect(parseMarkdown('1. First\n\n   Second')).toEqual([
        {
          type: 'list',
          ordered: true,
          items: [{ children: [t('First')], sublists: [{ type: 'paragraph', children: [t('Second')] }] }],
        },
      ]);
    });

    it('keeps blank-line-separated sibling items in one list', () => {
      expect(parseMarkdown('1. a\n\n2. b')).toEqual([
        { type: 'list', ordered: true, items: [{ children: [t('a')] }, { children: [t('b')] }] },
      ]);
    });

    it('still ends the item at a column-0 fence (strict CommonMark, #human-needed#582)', () => {
      const md = [
        '@kazw the staging box is ready.',
        '',
        '1. Reboot the box at the console (or over SSH):',
        '```sh',
        'sudo reboot',
        '```',
        '(If rebooting over SSH: `ssh host \'sudo reboot\'`.)',
        '2. Enter the LUKS passphrase at boot.',
        '   *(Expected: `nexus.service` is enabled.)*',
        '3. Reply "up" once booted.',
      ].join('\n');
      const blocks = parseMarkdown(md);
      expect(blocks.map((b) => b.type)).toEqual(['paragraph', 'list', 'code_block', 'paragraph', 'list']);
      expect(blocks[1]).toEqual({
        type: 'list',
        ordered: true,
        items: [{ children: [t('Reboot the box at the console (or over SSH):')] }],
      });
      expect(blocks[2]).toEqual({ type: 'code_block', lang: 'sh', code: 'sudo reboot' });
      expect(blocks[4]).toEqual({
        type: 'list',
        ordered: true,
        start: 2,
        items: [
          {
            children: [
              t('Enter the LUKS passphrase at boot.'),
              { type: 'break' },
              {
                type: 'em',
                children: [t('(Expected: '), { type: 'code', value: 'nexus.service' }, t(' is enabled.)')],
              },
            ],
          },
          { children: [t('Reply "up" once booted.')] },
        ],
      });
    });
  });
});

describe('flattenBlocks', () => {
  /** The run as text, a line break as a newline. */
  const text = (source: string) => {
    const read = (nodes: ReturnType<typeof flattenBlocks>): string =>
      nodes.map((n) => (n.type === 'break' ? '\n' : 'value' in n ? n.value : read(n.children))).join('');
    return read(flattenBlocks(parseMarkdown(source)));
  };

  it('gives each block a line of its own', () => {
    expect(text('# Title\n\nOne\n\n---\n\n> Two')).toBe('Title\nOne\nTwo');
    expect(text('```js\na();\nb();\n```')).toBe('a();\nb();');
    expect(text('| a | b |\n|---|---|\n| 1 | 2 |')).toBe('a | b\n1 | 2');
  });

  it('marks list items by their kind', () => {
    expect(text('- one\n  - two')).toBe('• one\n• two');
    expect(text('3. three\n4. four')).toBe('3. three\n4. four');
    expect(text('- [x] done\n- [ ] open')).toBe('☑ done\n☐ open');
  });

  it('keeps inline formatting, and a heading is bold', () => {
    expect(flattenBlocks(parseMarkdown('# Hi'))).toEqual([{ type: 'strong', children: [{ type: 'text', value: 'Hi' }] }]);
    expect(flattenBlocks(parseMarkdown('**a**'))).toEqual([{ type: 'strong', children: [{ type: 'text', value: 'a' }] }]);
    expect(flattenBlocks([])).toEqual([]);
  });
});

describe('parseMarkdown cache', () => {
  const fill = (tag: string, n: number) => {
    for (let i = 0; i < n; i++) parseMarkdown(`${tag} ${i}`);
  };

  it('gives the same nodes for the same text without parsing it again', () => {
    const source = '**cached** `once`\n\n- a\n- b';
    const first = parseMarkdown(source);
    expect(parseMarkdown(source)).toBe(first);
    expect(first).toEqual([
      {
        type: 'paragraph',
        children: [
          { type: 'strong', children: [{ type: 'text', value: 'cached' }] },
          { type: 'text', value: ' ' },
          { type: 'code', value: 'once' },
        ],
      },
      {
        type: 'list',
        ordered: false,
        items: [{ children: [{ type: 'text', value: 'a' }] }, { children: [{ type: 'text', value: 'b' }] }],
      },
    ]);
  });

  it('drops the least recently used text at its cap', () => {
    const old = parseMarkdown('evicted');
    const used = parseMarkdown('used again');
    fill('first', MARKDOWN_CACHE_SIZE - 2);
    expect(parseMarkdown('used again')).toBe(used);
    fill('second', 1);
    expect(parseMarkdown('used again')).toBe(used);
    const again = parseMarkdown('evicted');
    expect(again).not.toBe(old);
    expect(again).toEqual(old);
  });
});
