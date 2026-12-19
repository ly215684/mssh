import * as monaco from 'monaco-editor'
import type { ThemeMode } from '@shared/types'
import editorWorker from 'monaco-editor/editor/editor.worker.js?worker'
import jsonWorker from 'monaco-editor/language/json/json.worker.js?worker'
import cssWorker from 'monaco-editor/language/css/css.worker.js?worker'
import htmlWorker from 'monaco-editor/language/html/html.worker.js?worker'
import tsWorker from 'monaco-editor/language/typescript/ts.worker.js?worker'

// Monaco 的 worker 交由 Vite 以独立 chunk 打包，按语言标签选择对应 worker。
// 不再依赖 vite-plugin-monaco-editor（其在 Node 22+ 上使用已移除的 rmdirSync 递归参数，
// 导致 dev server 启动失败）。
;(self as unknown as { MonacoEnvironment: monaco.Environment }).MonacoEnvironment = {
  getWorker(_moduleId: string, label: string) {
    switch (label) {
      case 'json':
        return new jsonWorker()
      case 'css':
      case 'scss':
      case 'less':
        return new cssWorker()
      case 'html':
      case 'handlebars':
      case 'razor':
        return new htmlWorker()
      case 'typescript':
      case 'javascript':
        return new tsWorker()
      default:
        return new editorWorker()
    }
  },
}

/** 根据文件扩展名推断 Monaco 语言 ID */
export function detectLanguage(fileName: string): string {
  const ext = fileName.split('.').pop()?.toLowerCase() ?? ''
  const map: Record<string, string> = {
    js: 'javascript',
    mjs: 'javascript',
    cjs: 'javascript',
    jsx: 'javascript',
    ts: 'typescript',
    mts: 'typescript',
    cts: 'typescript',
    tsx: 'typescript',
    json: 'json',
    jsonc: 'json',
    html: 'html',
    htm: 'html',
    css: 'css',
    scss: 'scss',
    less: 'less',
    md: 'markdown',
    markdown: 'markdown',
    yml: 'yaml',
    yaml: 'yaml',
    xml: 'xml',
    sql: 'sql',
    sh: 'shell',
    bash: 'shell',
    zsh: 'shell',
    py: 'python',
    go: 'go',
    rs: 'rust',
    java: 'java',
    kt: 'kotlin',
    swift: 'swift',
    c: 'c',
    h: 'c',
    cpp: 'cpp',
    cc: 'cpp',
    cxx: 'cpp',
    hpp: 'cpp',
    cs: 'csharp',
    php: 'php',
    rb: 'ruby',
    lua: 'lua',
    pl: 'perl',
    r: 'r',
    dart: 'dart',
    vue: 'html',
    svelte: 'html',
    toml: 'ini',
    ini: 'ini',
    conf: 'ini',
    env: 'ini',
    dockerfile: 'dockerfile',
    makefile: 'makefile',
  }
  if (ext === '') {
    const lower = fileName.toLowerCase()
    if (lower === 'dockerfile') return 'dockerfile'
    if (lower === 'makefile') return 'makefile'
  }
  return map[ext] ?? 'plaintext'
}

/** 注册与应用色板匹配的 Monaco 主题 */
export function registerThemes() {
  monaco.editor.defineTheme('mssh-dark', {
    base: 'vs-dark',
    inherit: true,
    rules: [],
    colors: {
      'editor.background': '#0b0f0c',
      'editor.foreground': '#d9e4da',
      'editor.lineHighlightBackground': '#151c15',
      'editorLineNumber.foreground': '#556456',
      'editorLineNumber.activeForeground': '#7f8f81',
      'editor.selectionBackground': 'rgba(34, 197, 94, 0.3)',
      'editor.inactiveSelectionBackground': 'rgba(34, 197, 94, 0.15)',
      'editorCursor.foreground': '#22c55e',
      'editorWhitespace.foreground': '#3a4a3a',
      'editorIndentGuide.background': '#243024',
      'editorIndentGuide.activeBackground': '#3a4a3a',
      'editorWidget.background': '#151c15',
      'editorWidget.border': '#243024',
      'editorSuggestWidget.background': '#151c15',
      'editorSuggestWidget.border': '#243024',
      'editorSuggestWidget.selectedBackground': '#22301f',
      'input.background': '#0e130e',
      'input.border': '#243024',
      'scrollbarSlider.background': 'rgba(34, 197, 94, 0.2)',
      'scrollbarSlider.hoverBackground': 'rgba(34, 197, 94, 0.35)',
      'scrollbarSlider.activeBackground': 'rgba(34, 197, 94, 0.5)',
    },
  })

  monaco.editor.defineTheme('mssh-light', {
    base: 'vs',
    inherit: true,
    rules: [],
    colors: {
      'editor.background': '#ffffff',
      'editor.foreground': '#1f2328',
      'editor.lineHighlightBackground': '#f3f5f6',
      'editorLineNumber.foreground': '#9aa2ab',
      'editorLineNumber.activeForeground': '#5f6b76',
      'editor.selectionBackground': 'rgba(100, 116, 139, 0.22)',
      'editor.inactiveSelectionBackground': 'rgba(100, 116, 139, 0.12)',
      'editorCursor.foreground': '#475569',
      'editorWhitespace.foreground': '#d6dbdd',
      'editorIndentGuide.background': '#e8ebec',
      'editorIndentGuide.activeBackground': '#d6dbdd',
      'editorWidget.background': '#ffffff',
      'editorWidget.border': '#e6e8e8',
      'editorSuggestWidget.background': '#ffffff',
      'editorSuggestWidget.border': '#e6e8e8',
      'editorSuggestWidget.selectedBackground': '#eef1f2',
      'input.background': '#ffffff',
      'input.border': '#e6e8e8',
      'scrollbarSlider.background': 'rgba(100, 116, 139, 0.2)',
      'scrollbarSlider.hoverBackground': 'rgba(100, 116, 139, 0.35)',
      'scrollbarSlider.activeBackground': 'rgba(100, 116, 139, 0.5)',
    },
  })
}

export function getMonacoTheme(theme: ThemeMode): string {
  return theme === 'dark' ? 'mssh-dark' : 'mssh-light'
}

export { monaco }
