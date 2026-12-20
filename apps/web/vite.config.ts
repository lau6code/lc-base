import { fileURLToPath, URL } from 'node:url'

import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

// 代理到后端本机监听端口；变量名不能带 LC_ 前缀，否则后端会因未知配置变量启动失败。
const apiTarget = process.env.VITE_API_PROXY_TARGET ?? 'http://127.0.0.1:8082'

export default defineConfig({
  // 后端把 dist/ 挂在站点根路径，因此 base 必须是 '/'
  base: '/',
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    host: "0.0.0.0",
    port: 5173,
    proxy: {
      '/api': {
        target: apiTarget,
        changeOrigin: true,
      },
      '/setup': {
        target: apiTarget,
        changeOrigin: true,
        // 只有精确的 /setup 与 /setup/ 是前端路由；其余 /setup/* 是后端端点，
        // 被 SPA 拦截会返回 HTML 而不是 JSON，向导预填会静默失败。
        bypass(req) {
          const url = req.url ?? ''
          if (req.method === 'GET' && (url === '/setup' || url === '/setup/')) {
            return '/index.html'
          }
          return undefined
        },
      },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    chunkSizeWarningLimit: 1500,
  },
})
