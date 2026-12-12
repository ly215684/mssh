import { readFileSync } from 'node:fs'
import { defineConfig } from 'mygo-cli'

// 版本号以 package.json 为唯一来源（release.mjs 负责递增）
const pkg = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf-8')) as {
  version: string
}

export default defineConfig({
  name: 'mssh',
  slug: 'mssh',
  identifier: 'com.mssh.app',
  version: pkg.version,
  copyright: '© 2026 mssh',
  publisher: 'mssh',
  devUrl: 'http://localhost:3000',
  devCommand: 'pnpm dev:web',
  buildCommand: 'pnpm build:web',
  frontendDist: 'dist',
  bindings: 'src/lib/mygo.ts',
  out: 'release',
  updates: {
    // 更新签名公钥，由 `mygo keygen` 生成（私钥只在本地与 GitHub Secrets 中）
    publicKey: 'nSMocxxBlp8WTLEILTjZPx2aZ2VIYhhi+mfR9TfiMU8=',
    github: 'ly215684/mssh'
  },
  macos: {
    minimumSystemVersion: '12.0'
  },
  linux: {
    maintainer: 'mssh',
    comment: 'SSH & SFTP client',
    categories: ['Development', 'Network']
  }
})