import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig } from 'vite'

// Builds straight into the Go embed directory; `npm run dev` proxies the API to the Go server on :3000.
export default defineConfig({
  plugins: [svelte()],
  build: { outDir: '../internal/webui/dist', emptyOutDir: true },
  server: {
    proxy: {
      '/api': 'http://localhost:3000',
      '/uploads': 'http://localhost:3000',
    },
  },
})
