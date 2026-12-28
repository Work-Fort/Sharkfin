// SPDX-License-Identifier: Apache-2.0
// Reads the text of a fenced ```diff block for <void-diff>.

export interface DiffLine {
  kind: 'add' | 'del' | 'context';
  text: string;
  /** Line numbers in the old and the new file, when the hunk's `@@` line gives them. */
  old?: number;
  new?: number;
}

export interface DiffHunk {
  /** The `@@ -1,4 +1,5 @@` line as it was written. */
  header?: string;
  lines: DiffLine[];
}

export interface DiffFile {
  /** The file's path; `old → new` for a rename. */
  title?: string;
  /** What git says about the file besides its lines: modes, renames, "Binary files differ". */
  notes: string[];
  hunks: DiffHunk[];
  /** This file's part of the text, as it was written. */
  source: string;
}

const HUNK = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/;
const GIT_FILE = /^diff --git (?:"?a\/)?(.+?)"? "?b\/(.+?)"?$/;
const INDEX = /^index [0-9a-f]+\.\.[0-9a-f]+( \d+)?$/;
const NOTE =
  /^(old mode|new mode|deleted file mode|new file mode|similarity index|dissimilarity index|rename from|rename to|copy from|copy to|Binary files) /;
const NO_NEWLINE = /^\\ /;

/** The path of a `---` or `+++` line, without its a/ or b/ and its timestamp; null for /dev/null. */
function pathOf(line: string): string | null {
  const path = line.slice(4).split('\t')[0]!.trim().replace(/^"(.*)"$/, '$1');
  return path === '/dev/null' ? null : path.replace(/^[ab]\//, '');
}

const titleOf = (from: string | null, to: string | null) => (from && to && from !== to ? `${from} → ${to}` : (to ?? from ?? undefined));

/**
 * The files of a unified diff. A snippet with neither file names nor `@@` lines is one file with one hunk.
 * Null when some line is not part of a diff, or nothing is changed: the text is then best shown as it is.
 */
export function parseDiff(text: string): DiffFile[] | null {
  const lines = text.replace(/\r\n/g, '\n').replace(/\n+$/, '').split('\n');
  const files: { file: DiffFile; start: number }[] = [];
  let hunk: DiffHunk | null = null;
  // The next line numbers, and the lines the `@@` line still promises; null without one.
  let at: { old: number; new: number; oldLeft: number; newLeft: number } | null = null;

  const begin = (start: number, title?: string): DiffFile => {
    const file: DiffFile = { ...(title ? { title } : {}), notes: [], hunks: [], source: '' };
    files.push({ file, start });
    hunk = null;
    at = null;
    return file;
  };
  const current = () => files[files.length - 1]?.file;
  /** `---` and `+++` name a file, unless the hunk still has lines to come: then they are changed lines. */
  const namesFile = (i: number) =>
    lines[i]!.startsWith('--- ') &&
    !!lines[i + 1]?.startsWith('+++ ') &&
    (!at || (at.oldLeft <= 0 && at.newLeft <= 0) || HUNK.test(lines[i + 2] ?? ''));

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;

    const git = GIT_FILE.exec(line);
    if (git) {
      begin(i, titleOf(git[1]!, git[2]!));
      continue;
    }
    if (namesFile(i)) {
      const last = current();
      // After its `diff --git` line this is the same file.
      const file = last && last.hunks.length === 0 ? last : begin(i);
      file.title = titleOf(pathOf(line), pathOf(lines[i + 1]!));
      i++;
      continue;
    }
    const range = HUNK.exec(line);
    if (range) {
      const file: DiffFile = current() ?? begin(i);
      hunk = { header: line, lines: [] };
      file.hunks.push(hunk);
      at = { old: +range[1]!, new: +range[3]!, oldLeft: +(range[2] ?? 1), newLeft: +(range[4] ?? 1) };
      continue;
    }
    if (!hunk && current() && (INDEX.test(line) || NOTE.test(line))) {
      if (!INDEX.test(line)) current()!.notes.push(line);
      continue;
    }
    if (hunk && NO_NEWLINE.test(line)) continue;

    const mark = line[0];
    // An editor may have trimmed the space of an empty line.
    const kind = mark === '+' ? 'add' : mark === '-' ? 'del' : mark === ' ' || line === '' ? 'context' : null;
    if (!kind) return null;
    if (!hunk) {
      // Blank lines before a file or a hunk say nothing.
      if (line.trim() === '') continue;
      const file: DiffFile = current() ?? begin(i);
      hunk = { lines: [] };
      file.hunks.push(hunk);
    }
    const entry: DiffLine = { kind, text: line.slice(1) };
    if (at) {
      if (kind !== 'add') {
        entry.old = at.old++;
        at.oldLeft--;
      }
      if (kind !== 'del') {
        entry.new = at.new++;
        at.newLeft--;
      }
    }
    hunk.lines.push(entry);
  }

  const parsed = files.map(({ file, start }, i) => ({
    ...file,
    source: lines.slice(start, files[i + 1]?.start ?? lines.length).join('\n'),
  }));
  const changes = parsed.some((f) => f.notes.length > 0 || f.hunks.some((h) => h.lines.some((l) => l.kind !== 'context')));
  return changes ? parsed : null;
}
