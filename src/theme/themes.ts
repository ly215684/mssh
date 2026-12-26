import type { ITheme } from '@xterm/xterm'
import type { ThemeMode } from '@shared/types'
import type { DictKey } from '../i18n/zh-CN'

/** 主题元数据：设置页主题卡片与终端配色共用同一份取值 */
export interface ThemeMeta {
  id: ThemeMode
  /** 设置页展示名称的文案 key */
  labelKey: DictKey
  kind: 'dark' | 'light'
  /** 卡片预览用的代表色 */
  bg: string
  panel: string
  bd: string
  fg: string
  dim: string
  accent: string
  /** 终端配色 */
  termBg: string
  termFg: string
  termCursor: string
  termSelection: string
}

export const THEME_META: ThemeMeta[] = [
  {
    id: 'dark',
    labelKey: 'theme.dark',
    kind: 'dark',
    bg: '#0b0f0c',
    panel: '#10150f',
    bd: '#243024',
    fg: '#d9e4da',
    dim: '#7f8f81',
    accent: '#22c55e',
    termBg: '#0a0e0b',
    termFg: '#c9d6ca',
    termCursor: '#22c55e',
    termSelection: 'rgba(34, 197, 94, 0.3)',
  },
  {
    id: 'deepsea',
    labelKey: 'theme.deepsea',
    kind: 'dark',
    bg: '#0a0e16',
    panel: '#0f1420',
    bd: '#222c3f',
    fg: '#dbe4f0',
    dim: '#8593ab',
    accent: '#3b82f6',
    termBg: '#090d14',
    termFg: '#cdd8e6',
    termCursor: '#3b82f6',
    termSelection: 'rgba(59, 130, 246, 0.3)',
  },
  {
    id: 'plum',
    labelKey: 'theme.plum',
    kind: 'dark',
    bg: '#0c0a12',
    panel: '#121018',
    bd: '#282334',
    fg: '#e6e2f0',
    dim: '#928ba3',
    accent: '#8b5cf6',
    termBg: '#0a0810',
    termFg: '#d8d2e4',
    termCursor: '#8b5cf6',
    termSelection: 'rgba(139, 92, 246, 0.3)',
  },
  {
    id: 'onyx',
    labelKey: 'theme.onyx',
    kind: 'dark',
    bg: '#0d0f11',
    panel: '#131619',
    bd: '#262b30',
    fg: '#e2e6ea',
    dim: '#8d969f',
    accent: '#94a3b8',
    termBg: '#0b0d0f',
    termFg: '#d3d9df',
    termCursor: '#94a3b8',
    termSelection: 'rgba(148, 163, 184, 0.26)',
  },
  {
    id: 'celadon',
    labelKey: 'theme.celadon',
    kind: 'light',
    bg: '#f2f6f1',
    panel: '#fdfefc',
    bd: '#dfe8dc',
    fg: '#17221b',
    dim: '#67766b',
    accent: '#2f8f5b',
    termBg: '#fdfefc',
    termFg: '#1f2b23',
    termCursor: '#2f8f5b',
    termSelection: 'rgba(47, 143, 91, 0.2)',
  },
  {
    id: 'mist',
    labelKey: 'theme.mist',
    kind: 'light',
    bg: '#f3f6fb',
    panel: '#ffffff',
    bd: '#e1e8f2',
    fg: '#121a2a',
    dim: '#5f6f86',
    accent: '#2563eb',
    termBg: '#ffffff',
    termFg: '#1b2536',
    termCursor: '#2563eb',
    termSelection: 'rgba(37, 99, 235, 0.18)',
  },
  {
    id: 'violet',
    labelKey: 'theme.violet',
    kind: 'light',
    bg: '#f7f7fa',
    panel: '#ffffff',
    bd: '#e6e5ee',
    fg: '#191722',
    dim: '#66626f',
    accent: '#6d4aff',
    termBg: '#ffffff',
    termFg: '#221f2e',
    termCursor: '#6d4aff',
    termSelection: 'rgba(109, 74, 255, 0.18)',
  },
  {
    id: 'paper',
    labelKey: 'theme.paper',
    kind: 'light',
    bg: '#faf7f1',
    panel: '#fffdf9',
    bd: '#eae3d7',
    fg: '#221d17',
    dim: '#6f6559',
    accent: '#0f766e',
    termBg: '#fffdf9',
    termFg: '#241f18',
    termCursor: '#0f766e',
    termSelection: 'rgba(15, 118, 110, 0.18)',
  },
  {
    id: 'moonstone',
    labelKey: 'theme.moonstone',
    kind: 'light',
    bg: '#f6f7f7',
    panel: '#ffffff',
    bd: '#e6e8e8',
    fg: '#1a1e20',
    dim: '#646c6f',
    accent: '#475569',
    termBg: '#ffffff',
    termFg: '#1f2426',
    termCursor: '#475569',
    termSelection: 'rgba(71, 85, 105, 0.18)',
  },
]

export const THEME_OPTIONS = THEME_META

/** 历史版本只有 dark/light，旧的 light 统一迁移到青瓷 */
export function normalizeTheme(value: string | undefined | null): ThemeMode {
  if (value === 'dark') return 'dark'
  const hit = THEME_META.find(t => t.id === value)
  return hit ? hit.id : 'celadon'
}

/** ANSI 基础色：按明暗区分，与主题强调色解耦，保证命令输出配色语义正确 */
const ANSI_DARK = {
  black: '#1c231c',
  red: '#ef4444',
  green: '#22c55e',
  yellow: '#eab308',
  blue: '#38bdf8',
  magenta: '#c084fc',
  cyan: '#2dd4bf',
  white: '#d9e4da',
  brightBlack: '#55645b',
  brightRed: '#f87171',
  brightGreen: '#4ade80',
  brightYellow: '#facc15',
  brightBlue: '#7dd3fc',
  brightMagenta: '#d8b4fe',
  brightCyan: '#5eead4',
  brightWhite: '#f0f7f0',
}

const ANSI_LIGHT = {
  black: '#2b3138',
  red: '#d64545',
  green: '#2f9e5f',
  yellow: '#b5811c',
  blue: '#2f7fd0',
  magenta: '#9a5bd6',
  cyan: '#1f9188',
  white: '#d7dcd8',
  brightBlack: '#7a838a',
  brightRed: '#e05252',
  brightGreen: '#3cb371',
  brightYellow: '#c9952c',
  brightBlue: '#4a94dd',
  brightMagenta: '#ad74e0',
  brightCyan: '#2aa79b',
  brightWhite: '#ffffff',
}

/** 由主题元数据生成 xterm 配色 */
export function getTerminalTheme(id: ThemeMode): ITheme {
  const meta = THEME_META.find(t => t.id === id) ?? THEME_META[0]
  return {
    background: meta.termBg,
    foreground: meta.termFg,
    cursor: meta.termCursor,
    cursorAccent: meta.termBg,
    selectionBackground: meta.termSelection,
    ...(meta.kind === 'dark' ? ANSI_DARK : ANSI_LIGHT),
  }
}

/** 取主题强调色（关键词高亮中主机名固定使用该色） */
export function getTerminalAccent(id: ThemeMode): string {
  return (THEME_META.find(t => t.id === id) ?? THEME_META[0]).accent
}