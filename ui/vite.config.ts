import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  base: './',
  plugins: [vue()],
  build: {
    target: 'safari16',
    modulePreload: false,
    outDir: '../web/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
    license: { fileName: 'licenses.md' },
  },
})
