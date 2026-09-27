import { defineConfig } from 'vite';
import { fileURLToPath } from 'node:url';

export default defineConfig({
  root: 'web',
  resolve: {
    alias: [{ find: /^video\.js$/, replacement: fileURLToPath(new URL('./src/videojs.ts', import.meta.url)) }],
  },
  build: {
    outDir: 'assets',
    emptyOutDir: false,
    assetsDir: 'app',
    rollupOptions: {
      preserveEntrySignatures: 'strict',
      input: { index: 'web/index.html', controls: 'web/src/ui-controls.ts' },
      output: { entryFileNames: chunk => chunk.name === 'controls' ? 'app/controls.js' : 'app/[name]-[hash].js' },
    },
  },
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:3000',
      '/download': 'http://127.0.0.1:3000',
      '/media': 'http://127.0.0.1:3000',
    },
  },
});
