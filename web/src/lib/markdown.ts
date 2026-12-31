// SPDX-License-Identifier: Apache-2.0

export type TableAlign = 'left' | 'center' | 'right' | null;

export type InlineNode =
  | { type: 'text'; value: string }
  | { type: 'break' }
  | { type: 'code'; value: string }
  | { type: 'strong'; children: InlineNode[] }
  | { type: 'em'; children: InlineNode[] }
  | { type: 'strike'; children: InlineNode[] }
  | { type: 'link'; href: string; children: InlineNode[] };

export interface ListItemNode {
  children: InlineNode[];
  checked?: boolean;
  sublists?: BlockNode[];
}

export type BlockNode =
  | { type: 'paragraph'; children: InlineNode[] }
  | { type: 'heading'; level: 1 | 2 | 3 | 4 | 5 | 6; children: InlineNode[] }
  | { type: 'code_block'; lang?: string; code: string }
  | { type: 'blockquote'; children: BlockNode[] }
  | { type: 'list'; ordered: boolean; start?: number; items: ListItemNode[] }
  | { type: 'table'; alignments: TableAlign[]; headers: InlineNode[][]; rows: InlineNode[][][] }
  | { type: 'hr' };

const ALLOWED_PROTOCOLS = new Set(['http:', 'https:', 'mailto:']);
const SAFE_RELATIVE_PERMALINK_RE =
  /^(?:\?(?:channel|seq|message_id|messageId)=|(?:\/forts\/[^/]+)?\/chat(?:\/[^/?#]+)?(?:[?#]|$)|(?:\/forts\/[^/]+\/chat)?\/c\/[^/?#]+(?:\/\d+)?\/?(?:[?#]|$)|\/channels\/[^/?#]+(?:[?#]|$))/;
const ASCII_PUNCT_RE = /^[!"#$%&'()*+,\-./:;<=>?@[\\\]^_`{|}~]$/;
const WORD_CHAR_RE = /^[a-zA-Z0-9_]$/;
const HR_RE = /^[ ]{0,3}(?:(\*[ \t]*){3,}|(-[ \t]*){3,}|(_[ \t]*){3,})$/;
const HEADING_RE = /^[ ]{0,3}(#{1,6})[ \t]+(.+?)(?:[ \t]+#+[ \t]*)?$/;
const FENCE_OPEN_RE = /^[ ]{0,3}(`{3,}|~{3,})(.*)$/;
const QUOTE_RE = /^[ ]{0,3}>[ ]?(.*)$/;
const LIST_ITEM_RE = /^([ ]*)(?:([-*+])|(\d{1,9})([.)]))([ \t]+)(.*)$/;
const FENCE_CLOSE_RE = /^[ ]{0,3}(`{3,}|~{3,})[ \t]*$/;
const TASK_RE = /^\[([ xX])\][ \t]+([\s\S]*)$/;
const AUTOLINK_BOUNDARY_RE = /^[\s(\[{"'<>]$/;

/**
 * Validates and sanitizes link URLs, allowing http, https, mailto, and safe relative Sharkfin/Scope permalinks.
 */
export function sanitizeUrl(raw: string): string | null {
  if (!raw) return null;
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return null;
  }
  let trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith('<') && trimmed.endsWith('>') && trimmed.length > 2) {
    trimmed = trimmed.slice(1, -1).trim();
  }
  if (/^\s/.test(trimmed) || trimmed.startsWith('//') || trimmed.includes('\\')) return null;
  if (SAFE_RELATIVE_PERMALINK_RE.test(trimmed)) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed);
    if (!ALLOWED_PROTOCOLS.has(parsed.protocol)) return null;
    return trimmed;
  } catch {
    return null;
  }
}

function pushText(nodes: InlineNode[], value: string): void {
  if (!value) return;
  const last = nodes[nodes.length - 1];
  if (last && last.type === 'text') {
    last.value += value;
  } else {
    nodes.push({ type: 'text', value });
  }
}

function findMatchingClosingParen(text: string, openParenIdx: number): number {
  let depth = 0;
  for (let i = openParenIdx; i < text.length; i++) {
    const ch = text[i];
    if (ch === '\\' && i + 1 < text.length) {
      i++;
      continue;
    }
    if (ch === '\n') return -1;
    if (ch === '(') {
      depth++;
    } else if (ch === ')') {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function findClosingBracket(text: string, openBracketIdx: number): number {
  let depth = 0;
  for (let i = openBracketIdx; i < text.length; i++) {
    const ch = text[i];
    if (ch === '\\' && i + 1 < text.length) {
      i++;
      continue;
    }
    if (ch === '`') {
      let tickLen = 0;
      while (i + tickLen < text.length && text[i + tickLen] === '`') tickLen++;
      const closeTick = findClosingBackticks(text, i + tickLen, tickLen);
      if (closeTick !== -1) {
        i = closeTick + tickLen - 1;
        continue;
      }
    }
    if (ch === '[') depth++;
    else if (ch === ']') {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function findClosingBackticks(text: string, fromIdx: number, len: number): number {
  let i = fromIdx;
  while (i < text.length) {
    if (text[i] === '`') {
      let run = 0;
      while (i + run < text.length && text[i + run] === '`') run++;
      if (run === len) return i;
      i += run;
    } else {
      i++;
    }
  }
  return -1;
}

function findClosingDelim(
  text: string,
  fromIdx: number,
  delim: string,
  requireBoundary: boolean,
): number {
  for (let i = fromIdx; i <= text.length - delim.length; i++) {
    if (text[i] === '\\' && i + 1 < text.length) {
      i++;
      continue;
    }
    if (text[i] === '`') {
      let run = 0;
      while (i + run < text.length && text[i + run] === '`') run++;
      const closeTick = findClosingBackticks(text, i + run, run);
      if (closeTick !== -1) {
        i = closeTick + run - 1;
        continue;
      }
    }
    if (text.startsWith(delim, i)) {
      if (delim.length === 1 && text[i + 1] === delim[0]) {
        // Avoid matching single * inside ** as single close unless needed later.
        continue;
      }
      if (i > fromIdx && !/^\s$/.test(text[i - 1])) {
        if (requireBoundary) {
          const after = i + delim.length < text.length ? text[i + delim.length] : '';
          if (after && WORD_CHAR_RE.test(after)) continue;
        }
        return i;
      }
    }
  }
  return -1;
}

function trimAutolinkUrl(raw: string): string {
  let url = raw;
  while (url.length > 0) {
    const last = url[url.length - 1];
    if ('.,;:!?'.includes(last)) {
      url = url.slice(0, -1);
      continue;
    }
    if (last === ')') {
      const opens = (url.match(/\(/g) ?? []).length;
      const closes = (url.match(/\)/g) ?? []).length;
      if (closes > opens) {
        url = url.slice(0, -1);
        continue;
      }
    }
    break;
  }
  return url;
}

/** Parses inline GFM formatting without raw HTML interpretation. */
export function parseInlines(text: string): InlineNode[] {
  const nodes: InlineNode[] = [];
  let i = 0;

  while (i < text.length) {
    const ch = text[i];

    if (ch === '\n') {
      nodes.push({ type: 'break' });
      i++;
      continue;
    }

    if (ch === '\\' && i + 1 < text.length && ASCII_PUNCT_RE.test(text[i + 1])) {
      pushText(nodes, text[i + 1]);
      i += 2;
      continue;
    }

    if (ch === '`') {
      let run = 0;
      while (i + run < text.length && text[i + run] === '`') run++;
      const closeIdx = findClosingBackticks(text, i + run, run);
      if (closeIdx !== -1) {
        let code = text.slice(i + run, closeIdx).replace(/\n/g, ' ');
        if (code.length >= 2 && code.startsWith(' ') && code.endsWith(' ') && /[^ ]/.test(code)) {
          code = code.slice(1, -1);
        }
        nodes.push({ type: 'code', value: code });
        i = closeIdx + run;
        continue;
      }
      pushText(nodes, text.slice(i, i + run));
      i += run;
      continue;
    }

    // Images render as safe external links or plain text (never <img>).
    if (ch === '!' && text[i + 1] === '[') {
      const closeBracket = findClosingBracket(text, i + 1);
      if (closeBracket !== -1 && text[closeBracket + 1] === '(') {
        const closeParen = findMatchingClosingParen(text, closeBracket + 1);
        if (closeParen !== -1) {
          const alt = text.slice(i + 2, closeBracket).trim();
          const rawUrl = text.slice(closeBracket + 2, closeParen).trim();
          const safe = sanitizeUrl(rawUrl);
          if (safe) {
            nodes.push({
              type: 'link',
              href: safe,
              children: [{ type: 'text', value: alt || safe }],
            });
            i = closeParen + 1;
            continue;
          }
        }
      }
    }

    // Links [label](url)
    if (ch === '[') {
      const closeBracket = findClosingBracket(text, i);
      if (closeBracket !== -1 && text[closeBracket + 1] === '(') {
        const closeParen = findMatchingClosingParen(text, closeBracket + 1);
        if (closeParen !== -1) {
          const label = text.slice(i + 1, closeBracket);
          const rawUrl = text.slice(closeBracket + 2, closeParen);
          const safe = sanitizeUrl(rawUrl);
          if (safe) {
            nodes.push({
              type: 'link',
              href: safe,
              children: label ? parseInlines(label) : [{ type: 'text', value: safe }],
            });
            i = closeParen + 1;
            continue;
          }
        }
      }
    }

    // Bare URL autolink (http:// or https://)
    if (
      (text.startsWith('https://', i) || text.startsWith('http://', i)) &&
      (i === 0 || AUTOLINK_BOUNDARY_RE.test(text[i - 1]))
    ) {
      const rest = text.slice(i);
      const match = /^https?:\/\/[^\s<>"'`]+/.exec(rest);
      if (match) {
        const cleaned = trimAutolinkUrl(match[0]);
        const safe = sanitizeUrl(cleaned);
        if (safe) {
          nodes.push({
            type: 'link',
            href: safe,
            children: [{ type: 'text', value: safe }],
          });
          i += cleaned.length;
          continue;
        }
      }
    }

    // Strikethrough ~~...~~
    if (text.startsWith('~~', i) && i + 2 < text.length && !/^\s$/.test(text[i + 2])) {
      const closeIdx = findClosingDelim(text, i + 2, '~~', false);
      if (closeIdx !== -1) {
        nodes.push({ type: 'strike', children: parseInlines(text.slice(i + 2, closeIdx)) });
        i = closeIdx + 2;
        continue;
      }
    }

    // Bold+Italic ***...***
    if (text.startsWith('***', i) && i + 3 < text.length && !/^\s$/.test(text[i + 3])) {
      const closeIdx = findClosingDelim(text, i + 3, '***', false);
      if (closeIdx !== -1) {
        nodes.push({
          type: 'strong',
          children: [{ type: 'em', children: parseInlines(text.slice(i + 3, closeIdx)) }],
        });
        i = closeIdx + 3;
        continue;
      }
    }

    // Bold **...** or boundary-safe __...__
    if (text.startsWith('**', i) && i + 2 < text.length && !/^\s$/.test(text[i + 2])) {
      const closeIdx = findClosingDelim(text, i + 2, '**', false);
      if (closeIdx !== -1) {
        nodes.push({ type: 'strong', children: parseInlines(text.slice(i + 2, closeIdx)) });
        i = closeIdx + 2;
        continue;
      }
    }
    if (
      text.startsWith('__', i) &&
      (i === 0 || !WORD_CHAR_RE.test(text[i - 1])) &&
      i + 2 < text.length &&
      !/^\s$/.test(text[i + 2])
    ) {
      const closeIdx = findClosingDelim(text, i + 2, '__', true);
      if (closeIdx !== -1) {
        nodes.push({ type: 'strong', children: parseInlines(text.slice(i + 2, closeIdx)) });
        i = closeIdx + 2;
        continue;
      }
    }

    // Italic *...* or boundary-safe _..._
    if (ch === '*' && text[i + 1] !== '*' && i + 1 < text.length && !/^\s$/.test(text[i + 1])) {
      const closeIdx = findClosingDelim(text, i + 1, '*', false);
      if (closeIdx !== -1) {
        nodes.push({ type: 'em', children: parseInlines(text.slice(i + 1, closeIdx)) });
        i = closeIdx + 1;
        continue;
      }
    }
    if (
      ch === '_' &&
      text[i + 1] !== '_' &&
      (i === 0 || !WORD_CHAR_RE.test(text[i - 1])) &&
      i + 1 < text.length &&
      !/^\s$/.test(text[i + 1])
    ) {
      const closeIdx = findClosingDelim(text, i + 1, '_', true);
      if (closeIdx !== -1) {
        nodes.push({ type: 'em', children: parseInlines(text.slice(i + 1, closeIdx)) });
        i = closeIdx + 1;
        continue;
      }
    }

    pushText(nodes, ch);
    i++;
  }

  return nodes;
}

function splitTableRow(line: string): string[] {
  const cells: string[] = [];
  let cur = '';
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (ch === '\\' && line[i + 1] === '|') {
      cur += '|';
      i++;
      continue;
    }
    if (ch === '|') {
      cells.push(cur.trim());
      cur = '';
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());

  if (line.trim().startsWith('|') && cells.length > 0 && cells[0] === '') {
    cells.shift();
  }
  if (line.trim().endsWith('|') && cells.length > 0 && cells[cells.length - 1] === '') {
    cells.pop();
  }
  return cells;
}

function parseTableDelimiter(line: string): TableAlign[] | null {
  if (!line.includes('|')) return null;
  const cells = splitTableRow(line);
  if (cells.length === 0) return null;
  const aligns: TableAlign[] = [];
  for (const cell of cells) {
    if (!/^:?-{1,}:?$/.test(cell)) return null;
    const left = cell.startsWith(':');
    const right = cell.endsWith(':');
    if (left && right) aligns.push('center');
    else if (right) aligns.push('right');
    else if (left) aligns.push('left');
    else aligns.push(null);
  }
  return aligns;
}

function leadingSpaces(line: string): number {
  return /^[ ]*/.exec(line)![0].length;
}

function isBlockStarter(lines: string[], idx: number): boolean {
  const line = lines[idx];
  if (!line.trim()) return true;
  if (HR_RE.test(line)) return true;
  if (HEADING_RE.test(line)) return true;
  if (QUOTE_RE.test(line)) return true;
  if (LIST_ITEM_RE.test(line)) return true;
  const fence = FENCE_OPEN_RE.exec(line);
  if (fence && !(fence[1][0] === '`' && fence[2].includes('`'))) return true;
  if (idx + 1 < lines.length && line.includes('|') && parseTableDelimiter(lines[idx + 1]) !== null) {
    return true;
  }
  return false;
}

function parseBlocks(lines: string[]): BlockNode[] {
  const blocks: BlockNode[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    if (!line.trim()) {
      i++;
      continue;
    }

    // Fenced code block
    const fenceOpen = FENCE_OPEN_RE.exec(line);
    if (fenceOpen && !(fenceOpen[1][0] === '`' && fenceOpen[2].includes('`'))) {
      const fenceChar = fenceOpen[1][0];
      const fenceLen = fenceOpen[1].length;
      const info = fenceOpen[2].trim();
      const lang = info ? info.split(/\s+/)[0] : undefined;
      const codeLines: string[] = [];
      i++;
      while (i < lines.length) {
        const closeMatch = FENCE_CLOSE_RE.exec(lines[i]);
        if (closeMatch && closeMatch[1][0] === fenceChar && closeMatch[1].length >= fenceLen) {
          i++;
          break;
        }
        codeLines.push(lines[i]);
        i++;
      }
      blocks.push({ type: 'code_block', code: codeLines.join('\n'), ...(lang ? { lang } : {}) });
      continue;
    }

    // Horizontal rule (check before lists so --- isn't ambiguous)
    if (HR_RE.test(line)) {
      blocks.push({ type: 'hr' });
      i++;
      continue;
    }

    // ATX heading (requires space after # so #channel isn't affected)
    const headingMatch = HEADING_RE.exec(line);
    if (headingMatch) {
      const level = headingMatch[1].length as 1 | 2 | 3 | 4 | 5 | 6;
      blocks.push({ type: 'heading', level, children: parseInlines(headingMatch[2].trim()) });
      i++;
      continue;
    }

    // Blockquote
    if (QUOTE_RE.test(line)) {
      const quoteLines: string[] = [];
      while (i < lines.length) {
        const qm = QUOTE_RE.exec(lines[i]);
        if (!qm) break;
        quoteLines.push(qm[1]);
        i++;
      }
      blocks.push({ type: 'blockquote', children: parseBlocks(quoteLines) });
      continue;
    }

    // GFM pipe table
    if (i + 1 < lines.length && line.includes('|')) {
      const alignments = parseTableDelimiter(lines[i + 1]);
      const headerCells = alignments ? splitTableRow(line) : null;
      if (alignments && headerCells && headerCells.length === alignments.length) {
        const headers = headerCells.map((cell) => parseInlines(cell));
        const rows: InlineNode[][][] = [];
        i += 2;
        while (i < lines.length) {
          const rowLine = lines[i];
          if (!rowLine.trim() || !rowLine.includes('|') || isBlockStarter(lines, i)) break;
          const rawCells = splitTableRow(rowLine);
          const normalized: InlineNode[][] = [];
          for (let col = 0; col < alignments.length; col++) {
            normalized.push(parseInlines(rawCells[col] ?? ''));
          }
          rows.push(normalized);
          i++;
        }
        blocks.push({ type: 'table', alignments, headers, rows });
        continue;
      }
    }

    // Lists (ordered and unordered, with nesting and GFM task items)
    const firstListMatch = LIST_ITEM_RE.exec(line);
    if (firstListMatch) {
      const baseIndent = firstListMatch[1].length;
      const ordered = firstListMatch[3] != null;
      const start = ordered ? Number(firstListMatch[3]) : undefined;
      const items: ListItemNode[] = [];

      while (i < lines.length) {
        // Blank lines between sibling items keep the list going (loose list).
        if (!lines[i].trim()) {
          let look = i;
          while (look < lines.length && !lines[look].trim()) look++;
          const sib = look < lines.length ? LIST_ITEM_RE.exec(lines[look]) : null;
          if (sib && sib[1].length === baseIndent && (sib[3] != null) === ordered && !HR_RE.test(lines[look])) {
            i = look;
          } else {
            break;
          }
        }
        if (HR_RE.test(lines[i])) break;
        const m = LIST_ITEM_RE.exec(lines[i]);
        if (!m || m[1].length !== baseIndent || (m[3] != null) !== ordered) {
          break;
        }

        // CommonMark content width: indent + marker + spaces after the marker
        // (a single space counts when 5+ follow, as the rest would be indented code).
        const markerLen = m[2] != null ? 1 : m[3].length + 1;
        const spacesAfter = m[5].length;
        const contentWidth = baseIndent + markerLen + (spacesAfter >= 5 ? 1 : spacesAfter);
        const strip = (raw: string): string => raw.slice(Math.min(leadingSpaces(raw), contentWidth));

        let itemText = m[6];
        let checked: boolean | undefined;
        const taskMatch = TASK_RE.exec(itemText);
        if (taskMatch) {
          checked = taskMatch[1].toLowerCase() === 'x';
          itemText = taskMatch[2];
        }

        const nestedLines: string[] = [];
        let sawBlank = false;
        let openFence: { char: string; len: number } | null = null;
        // Whether a lazy (under-indented) line may continue the last nested paragraph.
        let nestedLazyOk = false;
        i++;
        while (i < lines.length) {
          const next = lines[i];
          const indent = leadingSpaces(next);

          // Inside a nested fenced code block: everything up to the closing fence belongs to it.
          if (openFence) {
            const stripped = strip(next);
            const close = FENCE_CLOSE_RE.exec(stripped);
            if (close && close[1][0] === openFence.char && close[1].length >= openFence.len) {
              openFence = null;
              nestedLazyOk = false;
            }
            nestedLines.push(next.trim() ? stripped : '');
            i++;
            continue;
          }

          if (!next.trim()) {
            // Peek ahead: keep blank line only if nested content follows at deeper indent.
            let look = i + 1;
            while (look < lines.length && !lines[look].trim()) look++;
            if (look < lines.length && leadingSpaces(lines[look]) > baseIndent) {
              nestedLines.push('');
              sawBlank = true;
              nestedLazyOk = false;
              i++;
              continue;
            }
            break;
          }
          if (HR_RE.test(next)) break;

          const subMatch = LIST_ITEM_RE.exec(next);
          if (subMatch) {
            if (subMatch[1].length > baseIndent) {
              nestedLines.push(strip(next));
              nestedLazyOk = true;
              i++;
              continue;
            }
            break;
          }

          if (indent > baseIndent) {
            const stripped = strip(next);
            const fence = FENCE_OPEN_RE.exec(stripped);
            if (fence && !(fence[1][0] === '`' && fence[2].includes('`'))) {
              openFence = { char: fence[1][0], len: fence[1].length };
              nestedLines.push(stripped);
              nestedLazyOk = false;
              i++;
              continue;
            }
            if (!sawBlank && nestedLines.length === 0 && !isBlockStarter(
                i + 1 < lines.length ? [stripped, strip(lines[i + 1])] : [stripped],
                0,
              )) {
              // Indented soft-break continuation of the item's own paragraph.
              itemText += '\n' + next.trimStart();
              i++;
              continue;
            }
            nestedLines.push(stripped);
            nestedLazyOk = true;
            i++;
            continue;
          }

          // Under-indented line: CommonMark lazy paragraph continuation, unless it starts a block.
          if (isBlockStarter(lines, i)) break;
          if (!sawBlank && nestedLines.length === 0) {
            itemText += '\n' + next.trimStart();
            i++;
            continue;
          }
          if (nestedLazyOk) {
            nestedLines.push(next.trimStart());
            i++;
            continue;
          }
          break;
        }

        // Split nested blocks vs trailing plain continuation lines if not a sublist.
        let sublists: BlockNode[] | undefined;
        if (nestedLines.length > 0) {
          const nestedBlocks = parseBlocks(nestedLines);
          if (nestedBlocks.length > 0) {
            sublists = nestedBlocks;
          }
        }

        items.push({
          children: parseInlines(itemText),
          ...(checked !== undefined ? { checked } : {}),
          ...(sublists ? { sublists } : {}),
        });
      }

      blocks.push({
        type: 'list',
        ordered,
        ...(ordered && start !== 1 ? { start } : {}),
        items,
      });
      continue;
    }

    // Paragraph (contiguous non-blank, non-block lines)
    const paraLines: string[] = [line];
    i++;
    while (i < lines.length && !isBlockStarter(lines, i)) {
      paraLines.push(lines[i]);
      i++;
    }
    blocks.push({ type: 'paragraph', children: parseInlines(paraLines.join('\n')) });
  }

  return blocks;
}

/** How many parsed texts are kept: a few channels' worth, so going back to one parses nothing again. */
export const MARKDOWN_CACHE_SIZE = 500;
/** Parsed texts by source, the least recently used first. */
const parsedBySource = new Map<string, readonly BlockNode[]>();

/**
 * Parses a message body into structured GFM Markdown block AST nodes. The same text gives the same nodes, so they must
 * not be changed.
 */
export function parseMarkdown(source: string): readonly BlockNode[] {
  if (!source) return [];
  let blocks = parsedBySource.get(source);
  if (blocks) {
    parsedBySource.delete(source);
  } else {
    blocks = parseBlocks(source.replace(/\r\n?/g, '\n').split('\n'));
    if (parsedBySource.size >= MARKDOWN_CACHE_SIZE) parsedBySource.delete(parsedBySource.keys().next().value!);
  }
  parsedBySource.set(source, blocks);
  return blocks;
}

/** The same blocks with `fix` applied to what is shown or used as it was written: code, its language and link addresses. */
export function mapLiterals(blocks: readonly BlockNode[], fix: (text: string) => string): BlockNode[] {
  const inlines = (nodes: InlineNode[]): InlineNode[] =>
    nodes.map((n) => {
      if (n.type === 'code') return { ...n, value: fix(n.value) };
      if (n.type === 'link') return { ...n, href: fix(n.href), children: inlines(n.children) };
      return 'children' in n ? { ...n, children: inlines(n.children) } : n;
    });
  return blocks.map((b): BlockNode => {
    switch (b.type) {
      case 'paragraph':
      case 'heading':
        return { ...b, children: inlines(b.children) };
      case 'code_block':
        return { ...b, code: fix(b.code), ...(b.lang ? { lang: fix(b.lang) } : {}) };
      case 'blockquote':
        return { ...b, children: mapLiterals(b.children, fix) };
      case 'list':
        return {
          ...b,
          items: b.items.map((i) => ({
            ...i,
            children: inlines(i.children),
            ...(i.sublists ? { sublists: mapLiterals(i.sublists, fix) } : {}),
          })),
        };
      case 'table':
        return { ...b, headers: b.headers.map(inlines), rows: b.rows.map((r) => r.map(inlines)) };
      case 'hr':
        return b;
    }
  });
}

/** Blocks as one run of inline nodes, a line for each, for a place that takes no blocks (a line-clamped caption). */
export function flattenBlocks(blocks: readonly BlockNode[]): InlineNode[] {
  return joinLines(blocks.flatMap(blockLines));
}

function joinLines(lines: InlineNode[][]): InlineNode[] {
  return lines.flatMap((line, i): InlineNode[] => (i ? [{ type: 'break' }, ...line] : line));
}

function blockLines(block: BlockNode): InlineNode[][] {
  switch (block.type) {
    case 'paragraph':
      return [block.children];
    case 'heading':
      return [[{ type: 'strong', children: block.children }]];
    case 'code_block':
      return block.code.split('\n').map((value) => [{ type: 'code', value }]);
    case 'blockquote':
      return block.children.flatMap(blockLines);
    case 'list':
      return block.items.flatMap((item, i) => {
        const bullet = block.ordered ? `${(block.start ?? 1) + i}.` : '•';
        const marker = item.checked == null ? bullet : item.checked ? '☑' : '☐';
        return [[{ type: 'text', value: `${marker} ` }, ...item.children], ...(item.sublists ?? []).flatMap(blockLines)];
      });
    case 'table':
      return [block.headers, ...block.rows].map((row) =>
        row.flatMap((cell, i): InlineNode[] => (i ? [{ type: 'text', value: ' | ' }, ...cell] : cell)),
      );
    case 'hr':
      return [];
  }
}

/** The text of inline Markdown, without its formatting. */
export function flattenInlines(nodes: InlineNode[]): string {
  return nodes
    .map((n) => (n.type === 'break' ? ' ' : 'value' in n ? n.value : flattenInlines(n.children)))
    .join('');
}
