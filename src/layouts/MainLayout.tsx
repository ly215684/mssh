import { useEffect } from 'react'
import { SquareTerminal, Plus } from 'lucide-react'
import { TitleBar } from './TitleBar'
import { Sidebar } from './Sidebar'
import { StatusBar } from './StatusBar'
import { Workspace } from './Workspace'
import { DEFAULT_TOOLBAR_ITEMS } from '@shared/types'
import { useAppStore } from '../stores/appStore'
import { useSessionStore, type ToolPanelId } from '../stores/sessionStore'
import { useUiStore } from '../stores/uiStore'
import { useT } from '../i18n/I18nProvider'
import { VncView } from '../pages/vnc/VncView'
import { AiFloatingPanel } from '../pages/ai/AiView'
import { Button } from '../components/ui'

/** 全局快捷键：Ctrl+Tab 切换下栏面板 / Ctrl+W 关闭连接页 / Ctrl+N 新建连接 / Ctrl+, 设置 */
function useHotkeys() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey) return
      // 焦点在终端内时不拦截（Ctrl+W 等需透传给 shell）
      const el = e.target as HTMLElement | null
      if (el && el.closest('.xterm')) return

      const { tabs, activeTabId, toolPanels, setToolPanel, closeTab } = useSessionStore.getState()
      const ui = useUiStore.getState()

      if (e.key === 'Tab') {
        e.preventDefault()
        const tab = tabs.find(t => t.id === activeTabId)
        if (!tab) return
        // 终端 / VNC 之外的连接页无下栏，忽略
        const items = (
          useAppStore.getState().settings.toolbar?.items ?? DEFAULT_TOOLBAR_ITEMS
        ).filter(i => i.enabled && i.id !== 'ai')
        if (items.length < 2) return
        const cur = toolPanels[tab.connectionId] ?? 'sftp'
        const idx = items.findIndex(i => i.id === cur)
        const next = items[(idx + (e.shiftKey ? -1 : 1) + items.length) % items.length]
        setToolPanel(tab.connectionId, next.id as ToolPanelId)
      } else if (e.key === 'w' || e.key === 'W') {
        e.preventDefault()
        if (activeTabId) closeTab(activeTabId)
      } else if (e.key === 'n' || e.key === 'N') {
        e.preventDefault()
        ui.openNewConn()
      } else if (e.key === ',') {
        e.preventDefault()
        ui.setSettingsOpen(true)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
}

/** 主界面骨架：标题栏 + [侧栏 | 连接工作区 + 状态栏] */
export function MainLayout() {
  useHotkeys()
  const activeTab = useSessionStore(s => s.tabs.find(x => x.id === s.activeTabId))
  const openNewConn = useUiStore(s => s.openNewConn)
  const setQuickConnOpen = useUiStore(s => s.setQuickConnOpen)
  const aiEnabled = useAppStore(s =>
    (s.settings.toolbar?.items ?? DEFAULT_TOOLBAR_ITEMS).some(i => i.id === 'ai' && i.enabled),
  )

  return (
    <div className="flex flex-col h-screen bg-bg text-fg">
      <TitleBar />
      <div className="flex flex-1 min-h-0">
        <Sidebar />
        <main className="flex flex-col flex-1 min-w-0">
          <div className="flex-1 min-h-0 relative overflow-hidden">
            {activeTab ? (
              activeTab.type === 'vnc' ? (
                <VncView key={activeTab.id} tab={activeTab} />
              ) : (
                <Workspace key={activeTab.id} tab={activeTab} />
              )
            ) : (
              <Welcome onQuick={() => setQuickConnOpen(true)} onNew={() => openNewConn()} />
            )}
            {/* AI 助手：右侧悬浮面板（不占用下栏页签），工具栏关闭 AI 入口时不渲染 */}
            {activeTab?.type === 'terminal' && aiEnabled && <AiFloatingPanel />}
          </div>
          <StatusBar />
        </main>
      </div>
    </div>
  )
}

/** 无连接页时的欢迎页 */
function Welcome({ onQuick, onNew }: { onQuick: () => void; onNew: () => void }) {
  const t = useT()
  return (
    <div className="flex flex-col items-center justify-center h-full gap-4 text-dim">
      <span className="size-14 rounded-2xl bg-accent-dim text-accent flex items-center justify-center">
        <SquareTerminal size={30} />
      </span>
      <div className="text-lg font-medium text-fg">mssh</div>
      <div className="text-xs text-faint">{t('quick.hint')}</div>
      <div className="flex gap-2.5 mt-1">
        <Button variant="primary" icon={<Plus size={14} />} onClick={onQuick}>
          {t('sidebar.quickConnect')}
        </Button>
        <Button onClick={onNew}>{t('sidebar.newConnection')}</Button>
      </div>
    </div>
  )
}