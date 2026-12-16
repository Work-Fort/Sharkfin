// SPDX-License-Identifier: Apache-2.0
// pdf.js ships its worker without types; the app only needs to load it.
declare module 'pdfjs-dist/legacy/build/pdf.worker.mjs' {
  export const WorkerMessageHandler: unknown;
}
