// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { MAX_VIEW_BYTES, documentKind, viewableKind } from '../../src/lib/documents';

const DOCX = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
const file = (filename: string, contentType: string, sizeBytes = 1000) => ({
  filename,
  contentType,
  sizeBytes,
  url: 'http://h/media/x',
});

describe('documentKind', () => {
  it('knows Markdown by its own types, or plain text named .md or .markdown', () => {
    expect(documentKind(file('notes.md', 'text/markdown'))).toBe('markdown');
    expect(documentKind(file('notes', 'text/x-markdown'))).toBe('markdown');
    expect(documentKind(file('README.md', 'text/plain'))).toBe('markdown');
    expect(documentKind(file('Notes.MARKDOWN', 'text/plain; charset=utf-8'))).toBe('markdown');
    expect(documentKind(file('notes.txt', 'text/plain'))).toBeNull();
    expect(documentKind(file('notes.md', 'application/octet-stream'))).toBeNull();
  });

  it('knows a PDF by its type', () => {
    expect(documentKind(file('handbook.pdf', 'application/pdf'))).toBe('pdf');
    expect(documentKind(file('handbook', 'application/pdf'))).toBe('pdf');
    expect(documentKind(file('handbook.pdf', 'application/octet-stream'))).toBeNull();
    expect(documentKind(file('handbook.pdf', 'text/plain'))).toBeNull();
  });

  it('knows a Word file by its type, or by .docx where it was stored as a plain archive', () => {
    expect(documentKind(file('plan.docx', DOCX))).toBe('docx');
    expect(documentKind(file('plan', DOCX))).toBe('docx');
    // Uploads from before the server kept the type.
    expect(documentKind(file('plan.docx', 'application/octet-stream'))).toBe('docx');
    expect(documentKind(file('plan.docx', 'application/zip'))).toBe('docx');
    expect(documentKind(file('plan.doc', 'application/msword'))).toBeNull();
    expect(documentKind(file('plan.zip', 'application/zip'))).toBeNull();
    expect(documentKind(file('plan.docx', 'text/plain'))).toBeNull();
  });

  it('leaves every other file alone', () => {
    expect(documentKind(file('cat.png', 'image/png'))).toBeNull();
    expect(documentKind(file('page.html', 'text/html'))).toBeNull();
    expect(documentKind(file('data.json', 'application/json'))).toBeNull();
  });
});

describe('viewableKind', () => {
  it('opens files up to 25 MB, and no larger', () => {
    expect(MAX_VIEW_BYTES).toBe(25 * 1024 * 1024);
    expect(viewableKind(file('a.pdf', 'application/pdf', MAX_VIEW_BYTES))).toBe('pdf');
    expect(viewableKind(file('a.pdf', 'application/pdf', MAX_VIEW_BYTES + 1))).toBeNull();
    expect(viewableKind(file('a.md', 'text/plain', MAX_VIEW_BYTES + 1))).toBeNull();
  });

  it('needs a link to fetch the file from', () => {
    expect(viewableKind({ ...file('a.pdf', 'application/pdf'), url: undefined })).toBeNull();
  });
});
