import { create } from 'zustand'
import type {
  AiSettings,
  AppSettings,
  Language,
  SshSettings,
  SyncSettings,
  TerminalHighlightSettings,
  TerminalSettings,
  ThemeMode,
  ToolbarSettings,
  WebDavSettings,
} from '@shared/types'
import { DEFAULT_SETTINGS } from '@shared/types'
import { normalizeTheme } from '../theme/themes'

interface AppState {
  settings: AppSettings
  loaded: boolean
  dataDir: string
  hydrate: (settings: AppSettings, dataDir: string) => void
  setSettings: (patch: Partial<AppSettings>) => void
  setTheme: (t: ThemeMode) => void
  setLanguage: (l: Language) => void
  setTerminal: (patch: Partial<TerminalSettings>) => void
  setTerminalHighlight: (patch: Partial<TerminalHighlightSettings>) => void
  setToolbar: (patch: Partial<ToolbarSettings>) => void
  setSsh: (patch: Partial<SshSettings>) => void
  setAi: (patch: Partial<AiSettings>) => void
  setSync: (patch: Partial<SyncSettings>) => void
  setWebdav: (patch: Partial<WebDavSettings>) => void
}

/** 应用设置 store（语言/主题等，持久化由主进程 configStore 负责） */
export const useAppStore = create<AppState>((set, get) => ({
  settings: { ...DEFAULT_SETTINGS },
  loaded: false,
  dataDir: '',

  hydrate: (settings, dataDir) =>
    set({
      settings: { ...settings, theme: normalizeTheme(settings.theme) },
      dataDir,
      loaded: true,
    }),

  setSettings: patch => {
    const settings = { ...get().settings, ...patch }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setTheme: theme => get().setSettings({ theme }),

  setLanguage: language => get().setSettings({ language }),

  setTerminal: patch => {
    const settings = { ...get().settings, terminal: { ...get().settings.terminal, ...patch } }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setTerminalHighlight: patch => {
    const settings = {
      ...get().settings,
      terminal: {
        ...get().settings.terminal,
        highlight: { ...get().settings.terminal.highlight, ...patch },
      },
    }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setSsh: patch => {
    const settings = { ...get().settings, ssh: { ...get().settings.ssh, ...patch } }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setToolbar: patch => {
    const settings = {
      ...get().settings,
      toolbar: { ...get().settings.toolbar, ...patch },
    }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setAi: patch => {
    const settings = { ...get().settings, ai: { ...get().settings.ai, ...patch } }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setSync: patch => {
    const settings = { ...get().settings, sync: { ...get().settings.sync, ...patch } }
    set({ settings })
    window.api.saveSettings(settings)
  },

  setWebdav: patch => {
    const settings = {
      ...get().settings,
      sync: {
        ...get().settings.sync,
        webdav: { ...get().settings.sync.webdav, ...patch },
      },
    }
    set({ settings })
    window.api.saveSettings(settings)
  },
}))
