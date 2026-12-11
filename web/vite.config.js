import { defineConfig } from 'vite'

export default defineConfig({
  server: {
    strictPort: true,
    proxy: { '/api': process.env.API_PROXY_TARGET || 'http://localhost:8080' },
  },
})
