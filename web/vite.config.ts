import { defineConfig } from 'vite';
import solid from '@solidjs/vite-plugin';
import { federation } from '@module-federation/vite';

export default defineConfig(({ mode }) => {
  if (mode === 'standalone') {
    return {
      base: './',
      plugins: [solid()],
      build: {
        target: 'esnext',
        outDir: 'dist',
        emptyOutDir: false,
      },
      worker: {
        format: 'es',
      },
    };
  }

  return {
    plugins: [
      solid(),
      federation({
        name: 'sharkfin',
        filename: 'remoteEntry.js',
        exposes: {
          './index': './src/index.tsx',
        },
        shared: {
          '@voidable/ui': { singleton: true },
          '@workfort/auth': { singleton: true, import: false },
        },
      }),
    ],
    build: {
      target: 'esnext',
      outDir: 'dist',
    },
    worker: {
      format: 'es',
    },
  };
});
