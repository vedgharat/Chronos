import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwind()],
  server: {
    host: '127.0.0.1',
    proxy: Object.fromEntries(['/api', '/healthz', '/readyz'].map(path => [path, {
      target: process.env.VITE_API_TARGET ?? 'http://127.0.0.1:8080',
      changeOrigin: false,
    }])),
  },
  test: { environment: 'jsdom', exclude: ['e2e/**', '**/node_modules/**', '**/dist/**'] },
})
