import { defineConfig } from 'vitest/config';
import type { Plugin } from 'vite';
import solid from '@solidjs/vite-plugin';

/**
 * `@workfort/ui/profile` registers Voidable's elements. Most tests here want them plain, and those that don't
 * import '@voidable/ui' themselves, so only the package's own import is left out.
 */
const plainElements: Plugin = {
  name: 'plain-elements',
  enforce: 'pre',
  resolveId: (id, importer) => (id === '@voidable/ui' && importer?.includes('/@workfort/ui/') ? '\0plain-elements' : undefined),
  load: (id) => (id === '\0plain-elements' ? 'export {}' : undefined),
};

export default defineConfig({
  plugins: [plainElements, solid()],
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./test/setup.ts'],
    server: { deps: { inline: ['@workfort/ui'] } },
    exclude: ['test/e2e/**', 'node_modules/**'],
  },
  resolve: {
    conditions: ['development', 'browser'],
  },
});
