// SPDX-License-Identifier: Apache-2.0
import type { Attachment } from '@workfort/sharkfin-client';

/** The files the app shows in its document viewer. */
export type DocumentKind = 'markdown' | 'pdf' | 'docx' | 'html';

/** The largest file the viewer opens: bigger ones can only be downloaded. */
export const MAX_VIEW_BYTES = 25 * 1024 * 1024;

const DOCX_TYPE = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';

/**
 * What kind of document a file is, from its type and, where the type alone can't tell, its name. The server names
 * types from the bytes, so Markdown arrives as text/plain and a Word file stored before it kept the Office type as
 * application/octet-stream (or zip). HTML is never stored under its own type: it arrives as application/octet-stream,
 * or as text/plain when its first bytes don't look like HTML.
 */
export function documentKind(a: Pick<Attachment, 'filename' | 'contentType'>): DocumentKind | null {
  const type = a.contentType.split(';')[0]!.trim().toLowerCase();
  const ext = /\.([a-z0-9]+)$/i.exec(a.filename)?.[1]?.toLowerCase() ?? '';
  if (type === 'text/markdown' || type === 'text/x-markdown') return 'markdown';
  if (type === 'text/plain' && (ext === 'md' || ext === 'markdown')) return 'markdown';
  if (type === 'application/pdf') return 'pdf';
  if (type === DOCX_TYPE) return 'docx';
  if ((type === 'application/octet-stream' || type === 'application/zip') && ext === 'docx') return 'docx';
  if (type === 'text/html') return 'html';
  if ((type === 'text/plain' || type === 'application/octet-stream') && (ext === 'html' || ext === 'htm')) return 'html';
  return null;
}

/**
 * Where an HTML file is served as a page, from a link to the file that goes through the daemon: its signature covers
 * both. The server sends the page with a sandbox policy, which lets its own scripts run only with `scripts`.
 */
export function htmlPreviewUrl(link: string, scripts: boolean): string {
  return link.replace(/(\/media\/[^/?#]+)(?=[?#]|$)/, `$1/${scripts ? 'html-preview-scripts' : 'html-preview'}`);
}

/** The kind of document the viewer can open this file as, or null if it can only be downloaded. */
export function viewableKind(a: Pick<Attachment, 'filename' | 'contentType' | 'sizeBytes' | 'url'>): DocumentKind | null {
  if (!a.url || a.sizeBytes > MAX_VIEW_BYTES) return null;
  return documentKind(a);
}
