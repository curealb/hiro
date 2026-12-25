import { defineConfig } from 'vite'

export default defineConfig({
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    license: { fileName: 'licenses.md' },
    rollupOptions: {
      output: {
        entryFileNames: 'hiro.js',
        chunkFileNames: '[name].js',
        assetFileNames: '[name][extname]',
        manualChunks: { markdown: ['react-markdown', 'remark-gfm'] },
      },
    },
  },
})
