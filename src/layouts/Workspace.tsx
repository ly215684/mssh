import { useEffect, useRef, useState } from 'react'
import { DEFAULT_TOOLBAR_ITEMS, type SessionTab } from '@shared/types'
import { useAppStore } from '../stores/appStore'
import { useConnStore } from '../stores/connStore'
import { useSessionStore } from '../stores/sessionStore'
import { TerminalView } from '../pages/terminal/TerminalView'
import { ToolPane } from './ToolPane'

/** 连接工作区：上栏终端 + 可拖拽分隔条 + 下栏功能面板 */
export function Workspace({ tab }: { tab: SessionTab }) {
  const conn = useConnStore(s => s.connections.find(c => c.id === tab.connectionId))
  const paneOpen = useSessionStore(s => s.toolPaneOpen[tab.connectionId] ?? true)
  const toolbarItems = useAppStore(s => s.settings.toolbar?.items) ?? DEFAULT_TOOLBAR_ITEMS
  const containerRef = useRef<HTMLDivElement>(null)
  const draggedRef = useRef(false)
  const [height, setHeight] = useState(0)

  // Telnet 无 SFTP / Docker 等能力；设置里关掉全部页签时不渲染下栏
  const canUseTools = (conn?.protocol ?? 'ssh') !== 'telnet'
  const hasTools = toolbarItems.some(it => it.enabled && it.id !== 'ai')
  const paneVisible = canUseTools && hasTools && paneOpen

  // 默认下栏高度按窗口比例，窗口尺寸变化时（未手动拖拽过）跟随调整
  useEffect(() => {
    const el = containerRef.current
    if (!el) return
    const apply = () => {
      if (draggedRef.current) return
      const h = el.clientHeight
      setHeight(Math.round(Math.min(Math.max(h * 0.42, 200), 440)))
    }
    apply()
    const ro = new ResizeObserver(apply)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  // 拖拽分隔条调整上下比例
  const startDrag = (e: React.PointerEvent) => {
    e.preventDefault()
    const el = containerRef.current
    if (!el) return
    const startY = e.clientY
    const startH = height
    const move = (ev: PointerEvent) => {
      const max = Math.max(el.clientHeight - 160, 120)
      const next = Math.round(startH + (startY - ev.clientY))
      draggedRef.current = true
      setHeight(Math.min(Math.max(next, 120), max))
    }
    const up = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      document.body.classList.remove('select-none')
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
    document.body.classList.add('select-none')
  }

  return (
    <div ref={containerRef} className="flex flex-col h-full min-h-0">
      <TerminalView tab={tab} />
      {paneVisible && (
        <>
          <div
            onPointerDown={startDrag}
            title="拖拽调整分栏高度"
            className="group h-[7px] shrink-0 flex items-center justify-center cursor-row-resize bg-bg border-t border-bd"
          >
            <span className="w-9 h-[3px] rounded-full bg-bd-strong transition-all group-hover:w-12 group-hover:bg-accent" />
          </div>
          {height > 0 && <ToolPane tab={tab} height={height} />}
        </>
      )}
    </div>
  )
}