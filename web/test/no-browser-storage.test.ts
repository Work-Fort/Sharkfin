// SPDX-License-Identifier: Apache-2.0
// Chat keeps nothing in the browser: preferences and drafts go to the user's preferences (lib/preferences.ts), unsent
// messages to the WorkFort app (stores/outbox.ts). This reads all source files; storage-trap.ts watches the running code.
import { readFileSync, readdirSync } from 'node:fs';
import { join, relative } from 'node:path';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';
import { WINDOW_STORAGE, takeStorageUses } from './storage-trap';

const ROOT = join(import.meta.dirname, '../..');
const SOURCES = ['web/src', 'client/ts/src'];

const BANNED = new Set<string>([...WINDOW_STORAGE, 'cookie']);
/** In text that could be run as code. `caches` and `cookie` alone are ordinary words. */
const BANNED_TEXT = /\b(localStorage|sessionStorage|indexedDB|cookieStore|openDatabase|(window|self|globalThis)\.caches|document\.cookie)\b/;

/** Each use with its line. Comments don't count. */
function storageUses(name: string, text: string): string[] {
  const found: string[] = [];
  const file = ts.createSourceFile(name, text, ts.ScriptTarget.Latest, true, name.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const visit = (node: ts.Node): void => {
    const literal = ts.isStringLiteralLike(node) || ts.isTemplateHead(node) || ts.isTemplateMiddleOrTemplateTail(node) || ts.isJsxText(node);
    if ((ts.isIdentifier(node) && BANNED.has(node.text)) || (literal && (BANNED.has(node.text) || BANNED_TEXT.test(node.text)))) {
      found.push(`${name}:${file.getLineAndCharacterOfPosition(node.getStart()).line + 1}: ${node.getText()}`);
    }
    ts.forEachChild(node, visit);
  };
  visit(file);
  return found;
}

const sourceFiles = SOURCES.flatMap((dir) =>
  readdirSync(join(ROOT, dir), { recursive: true, encoding: 'utf-8' })
    .filter((f) => /\.[cm]?[jt]sx?$/.test(f) && !/\.test\.[jt]sx?$/.test(f))
    .map((f) => join(ROOT, dir, f)),
);

describe('no browser storage', () => {
  it('is used in the source of Chat and its client', () => {
    for (const dir of SOURCES) expect(sourceFiles.filter((f) => f.startsWith(join(ROOT, dir))).length, dir).toBeGreaterThan(2);
    expect(sourceFiles.flatMap((f) => storageUses(relative(ROOT, f), readFileSync(f, 'utf-8')))).toEqual([]);
  });

  it('is used in the page of Chat', () => {
    expect(readFileSync(join(ROOT, 'web/index.html'), 'utf-8')).not.toMatch(BANNED_TEXT);
  });

  it.each([
    'localStorage.getItem("a")',
    'window.sessionStorage.clear()',
    'globalThis["indexedDB"].open("a")',
    'const { caches } = window',
    'self.caches.open("a")',
    'document.cookie = "a=1"',
    'const { cookie } = document',
    'await cookieStore.get("a")',
    'window.openDatabase?.("a")',
    'const run = `<script>localStorage.a = ${1}</script>`',
    'const s = () => <p>{localStorage.a}</p>',
  ])('is found in: %s', (code) => {
    expect(storageUses('a.tsx', code)).not.toEqual([]);
  });

  it('is not found in comments and ordinary words', () => {
    expect(storageUses('a.ts', '// not localStorage\n/* document.cookie */\nconst text = "It caches a cookie";')).toEqual([]);
  });

  it.each([...WINDOW_STORAGE.map((name) => [name, () => (window as never)[name]] as const), ['cookie', () => document.cookie] as const])(
    'throws and is recorded while tests run: %s',
    (name, use) => {
      try {
        use();
      } catch {
        // As code that only works around missing storage does.
      }
      const uses = takeStorageUses();
      expect(uses).toHaveLength(1);
      expect(uses[0]).toContain(name);
    },
  );
});
