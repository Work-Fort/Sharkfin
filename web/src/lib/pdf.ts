// SPDX-License-Identifier: Apache-2.0
// PDF files for the document viewer, through pdf.js. Loaded only when a PDF is first opened. The legacy build:
// Scope Desktop shows the app in WebKitGTK, whose releases lag behind what the modern build expects.
import * as pdfjs from 'pdfjs-dist/legacy/build/pdf.mjs';
import type { PDFDocumentProxy } from 'pdfjs-dist/legacy/build/pdf.mjs';

export type { PDFDocumentProxy, PDFPageProxy, RenderTask } from 'pdfjs-dist/legacy/build/pdf.mjs';

let worker: pdfjs.PDFWorker | undefined;

/**
 * The one pdf.js worker of the page. Where the page may not start it (a host page on another origin than the
 * remote's chunks), pdf.js runs on the main thread, with the worker code imported here.
 */
async function pdfWorker(): Promise<pdfjs.PDFWorker> {
  if (worker && !worker.destroyed) return worker;
  try {
    const port = new Worker(new URL('./pdf-worker.ts', import.meta.url), { type: 'module', name: 'sharkfin-pdf' });
    worker = new pdfjs.PDFWorker({ port: port as unknown as null });
  } catch {
    (globalThis as { pdfjsWorker?: unknown }).pdfjsWorker = await import('pdfjs-dist/legacy/build/pdf.worker.mjs');
    worker = new pdfjs.PDFWorker();
  }
  return worker;
}

/** An open PDF, and how to let go of it. */
export interface OpenPdf {
  pdf: PDFDocumentProxy;
  close(): Promise<void>;
}

/** Opens a PDF from its bytes, with nothing in it run as code. */
export async function openPdf(data: ArrayBuffer): Promise<OpenPdf> {
  const task = pdfjs.getDocument({
    // A copy: pdf.js hands its data to the worker, which leaves the caller's buffer empty.
    data: new Uint8Array(data.slice(0)),
    worker: await pdfWorker(),
    // No code from the file: pdf.js 6 has no eval path left, and this keeps it so on any version that has one.
    isEvalSupported: false,
    enableXfa: false,
    // Pages are drawn on the page's own canvases: no second worker, nothing more to load.
    disableWorkerRendering: true,
  } as Parameters<typeof pdfjs.getDocument>[0]);
  try {
    return { pdf: await task.promise, close: () => task.destroy() };
  } catch (err) {
    void task.destroy();
    throw err;
  }
}
