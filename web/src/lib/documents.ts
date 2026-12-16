// SPDX-License-Identifier: Apache-2.0
import type { Attachment } from '@workfort/sharkfin-client';

/** The files the app shows in its document viewer. */
export type DocumentKind = 'markdown' | 'pdf' | 'docx';

/** The largest file the viewer opens: bigger ones can only be downloaded. */
export const MAX_VIEW_BYTES = 25 * 1024 * 1024;

const DOCX_TYPE = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';

/**
 * What kind of document a file is, from its type and, where the type alone can't tell, its name. The server names
 * types from the bytes, so Markdown arrives as text/plain and a Word file stored before it kept the Office type as
 * application/octet-stream (or zip).
 */
export function documentKind(a: Pick<Attachment, 'filename' | 'contentType'>): DocumentKind | null {
  const type = a.contentType.split(';')[0]!.trim().toLowerCase();
  const ext = /\.([a-z0-9]+)$/i.exec(a.filename)?.[1]?.toLowerCase() ?? '';
  if (type === 'text/markdown' || type === 'text/x-markdown') return 'markdown';
  if (type === 'text/plain' && (ext === 'md' || ext === 'markdown')) return 'markdown';
  if (type === 'application/pdf') return 'pdf';
  if (type === DOCX_TYPE) return 'docx';
  if ((type === 'application/octet-stream' || type === 'application/zip') && ext === 'docx') return 'docx';
  return null;
}

/** The kind of document the viewer can open this file as, or null if it can only be downloaded. */
export function viewableKind(a: Pick<Attachment, 'filename' | 'contentType' | 'sizeBytes' | 'url'>): DocumentKind | null {
  if (!a.url || a.sizeBytes > MAX_VIEW_BYTES) return null;
  return documentKind(a);
}
