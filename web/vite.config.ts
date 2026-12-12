import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';
import { federation } from '@module-federation/vite';

const ortExternWasmEntry = resolve(
  dirname(fileURLToPath(import.meta.url)),
  'node_modules/onnxruntime-web/dist/ort.wasm.min.mjs',
);

export default defineConfig(({ mode }) => {
  const resolveConfig = {
    alias: {
      'onnxruntime-web/wasm': ortExternWasmEntry,
    },
  };

  if (mode === 'standalone') {
    return {
      base: './',
      resolve: resolveConfig,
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
    resolve: resolveConfig,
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
    worker: {
      format: 'es',
    },
  };
});
