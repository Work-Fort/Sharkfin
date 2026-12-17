import { defineConfig } from 'vitest/config';
import solid from '@solidjs/vite-plugin';

export default defineConfig({
  plugins: [solid()],
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./test/setup.ts'],
    exclude: ['test/e2e/**', 'node_modules/**'],
  },
  resolve: {
    conditions: ['development', 'browser'],
  },
});
