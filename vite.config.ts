import { defineConfig } from 'vite'
import path from 'node:path'
import { readFileSync } from 'node:fs'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const pkg: { version: string } = JSON.parse(
  readFileSync(new URL('./package.json', import.meta.url), 'utf-8'),
)

// https://vitejs.dev/config/
export default defineConfig({
  define: {
    // 注入应用版本号（StatusBar 显示 / 关于信息）
    __APP_VERSION__: JSON.stringify(pkg.version),
  },
  resolve: {
    alias: {
      // 主/渲染共享的类型与 API 声明（原 electron/shared）
      '@shared': path.resolve(__dirname, 'src/shared'),
    },
  },
  // Windows 上 Hyper-V/WinNAT 会预留 51xx 端口段，默认 5173 可能报 EACCES 无法监听，
  // 改用未被预留的 3000；mygo.config.ts 的 devUrl 与此保持一致
  server: {
    port: 3000,
    strictPort: true,
  },
  // noVNC 1.7 的模块含顶层 await（WebCodecs H264 能力探测），需 es2022 target
  build: {
    target: 'es2022',
    outDir: 'dist',
  },
  optimizeDeps: {
    esbuildOptions: {
      target: 'es2022',
    },
  },
  plugins: [tailwindcss(), react()],
})