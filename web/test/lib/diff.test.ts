// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { parseDiff } from '../../src/lib/diff';

const GIT = [
  'diff --git a/pkg/a.go b/pkg/a.go',
  'index 1111111..2222222 100644',
  '--- a/pkg/a.go',
  '+++ b/pkg/a.go',
  '@@ -10,3 +10,4 @@ func main() {',
  ' \tone',
  '-\ttwo',
  '+\t2',
  '+\t3',
  ' \tfour',
].join('\n');

describe('parseDiff', () => {
  it('reads a git patch with its file name and line numbers', () => {
    const [file, ...rest] = parseDiff(GIT)!;
    expect(rest).toEqual([]);
    expect(file!.title).toBe('pkg/a.go');
    expect(file!.notes).toEqual([]);
    expect(file!.source).toBe(GIT);
    expect(file!.hunks).toEqual([
      {
        header: '@@ -10,3 +10,4 @@ func main() {',
        lines: [
          { kind: 'context', text: '\tone', old: 10, new: 10 },
          { kind: 'del', text: '\ttwo', old: 11 },
          { kind: 'add', text: '\t2', new: 11 },
          { kind: 'add', text: '\t3', new: 12 },
          { kind: 'context', text: '\tfour', old: 12, new: 13 },
        ],
      },
    ]);
  });

  it('splits a patch by file, with and without git headers', () => {
    const second = '--- old.sql\t2026-01-01\n+++ new.sql\t2026-01-02\n@@ -1 +1 @@\n-a\n+b';
    const files = parseDiff(`${GIT}\n${second}`)!;
    expect(files.map((f) => f.title)).toEqual(['pkg/a.go', 'old.sql → new.sql']);
    expect(files.map((f) => f.source)).toEqual([GIT, second]);
  });

  it('keeps changed lines that look like file names inside their hunk', () => {
    const [file, ...rest] = parseDiff('--- a/q.sql\n+++ b/q.sql\n@@ -1,2 +1,2 @@\n--- old comment\n+++ new\n x')!;
    expect(rest).toEqual([]);
    expect(file!.hunks[0]!.lines.map((l) => [l.kind, l.text])).toEqual([
      ['del', '-- old comment'],
      ['add', '++ new'],
      ['context', 'x'],
    ]);
  });

  it('names added and deleted files, and notes what git says about a file', () => {
    expect(parseDiff('--- /dev/null\n+++ b/new.ts\n@@ -0,0 +1 @@\n+x')![0]!.title).toBe('new.ts');
    expect(parseDiff('--- a/gone.ts\n+++ /dev/null\n@@ -1 +0,0 @@\n-x')![0]!.title).toBe('gone.ts');
    const renamed = parseDiff('diff --git a/x.ts b/y.ts\nsimilarity index 100%\nrename from x.ts\nrename to y.ts')![0]!;
    expect(renamed.title).toBe('x.ts → y.ts');
    expect(renamed.notes).toEqual(['similarity index 100%', 'rename from x.ts', 'rename to y.ts']);
    expect(renamed.hunks).toEqual([]);
  });

  it('reads a snippet without file names or @@ lines', () => {
    const [file] = parseDiff('-old\n+new\n same\n\n+more\n')!;
    expect(file!.title).toBeUndefined();
    expect(file!.hunks[0]!.header).toBeUndefined();
    expect(file!.hunks[0]!.lines.map((l) => l.kind)).toEqual(['del', 'add', 'context', 'context', 'add']);
    expect(parseDiff('--- a/x\n+++ b/x\n-old\n+new')![0]!.title).toBe('x');
  });

  it('refuses text that is not a diff throughout, or changes nothing', () => {
    expect(parseDiff('func main() {\n-a\n+b\n}')).toBeNull();
    expect(parseDiff(`Subject: a patch\n\n${GIT}`)).toBeNull();
    expect(parseDiff('@@@ -1,2 -1,2 +1,3 @@@\n++x')).toBeNull();
    expect(parseDiff(' only\n context')).toBeNull();
    expect(parseDiff('')).toBeNull();
  });
});
