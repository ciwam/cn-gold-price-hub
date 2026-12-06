import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发时 API 代理到本地 Go 服务
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
})
