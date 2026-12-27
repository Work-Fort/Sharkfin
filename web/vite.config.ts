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
    // Workers and the STEP reader are found from the file that asks for them: Scope serves the remote under a prefix.
    experimental: {
      renderBuiltUrl: (_file, { hostType }) => (hostType === 'js' ? { relative: true } : undefined),
    },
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
