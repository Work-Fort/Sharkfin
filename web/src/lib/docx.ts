// SPDX-License-Identifier: Apache-2.0
// Word files for the document viewer: mammoth makes semantic HTML of them, and DOMPurify makes that HTML safe to
// put in the page. Loaded only when a Word file is first opened.
import mammoth from 'mammoth';
import DOMPurify from 'dompurify';

/** The pictures a document may show: its own, embedded as data URLs, or blob URLs made from them. */
const IMAGE_SRC = /^(?:data:image\/(?:png|jpeg|gif|webp|avif|bmp);base64,|blob:)/i;
/** Where a link may go. Everything else (javascript:, data:, vbscript:, relative paths) loses its href. */
const LINK_HREF = /^(?:https?:|mailto:|#)/i;

const purifier = DOMPurify(window);
purifier.addHook('afterSanitizeAttributes', (node) => {
  if (node.localName === 'a') {
    const href = node.getAttribute('href');
    if (href !== null && !LINK_HREF.test(href.trim())) node.removeAttribute('href');
    if (node.hasAttribute('href') && !href!.trim().startsWith('#')) {
      node.setAttribute('target', '_blank');
      node.setAttribute('rel', 'noopener noreferrer');
    } else {
      node.removeAttribute('target');
    }
  }
  if (node.localName === 'img' && !IMAGE_SRC.test(node.getAttribute('src') ?? '')) node.remove();
});

/** HTML from a Word file, reduced to text, structure, links and its own pictures. */
export function sanitizeDocxHtml(html: string): string {
  return purifier.sanitize(html, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ['style', 'script', 'iframe', 'frame', 'object', 'embed', 'form', 'input', 'button', 'textarea', 'select', 'link', 'meta', 'base', 'svg', 'math', 'video', 'audio', 'source'],
    FORBID_ATTR: ['style', 'class', 'id', 'srcset', 'formaction', 'xlink:href'],
    ALLOW_DATA_ATTR: false,
    // The hook above decides which of these each element keeps.
    ALLOWED_URI_REGEXP: /^(?:https?:|mailto:|#|blob:|data:image\/)/i,
  });
}

/** Converts a Word file to safe HTML. Rejects when the file isn't one mammoth can read. */
export async function convertDocx(data: ArrayBuffer): Promise<string> {
  const result = await mammoth.convertToHtml(
    // The browser build reads arrayBuffer, the Node one (unit tests) buffer: both take the bytes as they are.
    { arrayBuffer: data, buffer: data } as unknown as { arrayBuffer: ArrayBuffer },
    {
      // Pictures stay in the page as data URLs: nothing is fetched from elsewhere.
      convertImage: mammoth.images.imgElement(async (image) => ({
        src: `data:${image.contentType};base64,${await image.readAsBase64String()}`,
      })),
    },
  );
  return sanitizeDocxHtml(result.value);
}
