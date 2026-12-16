// SPDX-License-Identifier: Apache-2.0
// The pdf.js worker. Started as a module worker by lib/pdf.ts, so Vite bundles it next to the chunk that starts
// it, in the standalone build and in the module-federation remote alike.
import 'pdfjs-dist/legacy/build/pdf.worker.mjs';
