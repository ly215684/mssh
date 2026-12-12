/// <reference types="vite/client" />

import type { RendererApi } from '@shared/api'

declare global {
  /** 由 vite.config define 注入的应用版本号 */
  const __APP_VERSION__: string

  interface Window {
    api: RendererApi
  }
}

export {}
