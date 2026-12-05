import { defineConfig } from 'vite';

export default defineConfig({
  root: 'web',
  build: {
    outDir: 'assets',
    emptyOutDir: false,
    assetsDir: 'app',
    rollupOptions: {
      preserveEntrySignatures: 'strict',
      input: { index: 'web/index.html', controls: 'web/src/ui-controls.ts' },
      output: {
        entryFileNames: chunk => chunk.name === 'controls' ? 'app/controls.js' : 'app/[name]-[hash].js',
        manualChunks(id) {
          if (id.includes('/node_modules/@videojs/') || id.includes('/node_modules/hls.js/')) {
            return 'videojs';
          }
          return undefined;
        },
      },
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
