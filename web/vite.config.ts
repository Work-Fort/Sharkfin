import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';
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
          'solid-js': { singleton: true },
          '@voidable/ui': { singleton: true },
          '@workfort/auth': { singleton: true, import: false },
        },
      }),
    ],
    build: {
      target: 'esnext',
      outDir: 'dist',
    },
  };
});
