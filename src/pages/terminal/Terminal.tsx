import { useEffect, useRef } from 'react'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { useAppStore } from '../../stores/appStore'
import { getTerminalTheme } from '../../theme/themes'
import { Clipboard, Copy } from 'lucide-react'
import { useCtxStore } from '../../components/ui/ContextMenu'

interface TermProps {
  /** SSH 会话 id；变化时重建终端（重连场景） */
  sessionId: string
}

/** xterm.js 封装：数据流、自适应、主题/设置热更新、右键复制粘贴 */
export function Term({ sessionId }: TermProps) {
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<Terminal | null>(null)
  const fitRef = useRef<FitAddon | null>(null)

  const theme = useAppStore(s => s.settings.theme)
  const ts = useAppStore(s => s.settings.terminal)

  // 创建终端 + 订阅数据流
  useEffect(() => {
    const el = hostRef.current
    if (!el) return

    const term = new Terminal({
      fontFamily: ts.fontFamily,
      fontSize: ts.fontSize,
      cursorStyle: ts.cursorStyle,
      cursorBlink: ts.cursorBlink,
      scrollback: ts.scrollback,
      theme: getTerminalTheme(theme),
    })
    termRef.current = term

    const fit = new FitAddon()
    fitRef.current = fit
    term.loadAddon(fit)
    term.loadAddon(new WebLinksAddon())
    term.open(el)
    fit.fit()

    const offData = window.api.onSshData(sessionId, d => term.write(d))
    const dataSub = term.onData(d => window.api.sshWrite(sessionId, d))
    const resizeSub = term.onResize(({ cols, rows }) => window.api.sshResize(sessionId, cols, rows))
    window.api.sshResize(sessionId, term.cols, term.rows)

    const ro = new ResizeObserver(() => {
      if (el.clientWidth > 0 && el.clientHeight > 0) fit.fit()
    })
    ro.observe(el)
    term.focus()

    /** 粘贴：规范化换行 + bracketed paste 自动处理 */
    const doPaste = async () => {
      const text = await window.api.clipboardReadText()
      if (!text) return
      // Windows \r\n、Unix \n 统一为终端回车 \r
      const normalized = text.replace(/\r\n/g, '\r').replace(/\n/g, '\r')
      // term.paste 自动处理 bracketed paste mode：shell 启用时多行内容
      // 整体插入（不逐行执行，等用户回车确认）；未启用时直接发送
      term.paste(normalized)
      // 右键菜单粘贴后焦点仍停在菜单/页面上，回归终端以便直接输入
      term.focus()
    }

    // Ctrl+Shift+V (Win/Linux) / Cmd+V (macOS) 粘贴
    term.attachCustomKeyEventHandler((e: KeyboardEvent) => {
      if (e.type !== 'keydown') return true
      const isPaste =
        (e.ctrlKey && e.shiftKey && (e.key === 'V' || e.key === 'v')) ||
        (e.metaKey && (e.key === 'v' || e.key === 'V'))
      if (isPaste) {
        e.preventDefault()
        void doPaste()
        return false
      }
      // Ctrl+Shift+C 复制选中
      const isCopy =
        (e.ctrlKey && e.shiftKey && (e.key === 'C' || e.key === 'c')) ||
        (e.metaKey && (e.key === 'c' || e.key === 'C'))
      if (isCopy && term.hasSelection()) {
        e.preventDefault()
        void window.api.clipboardWriteText(term.getSelection()).then(() => term.clearSelection())
        return false
      }
      return true
    })

    // 右键菜单：复制选中 / 粘贴剪贴板
    const onContextMenu = async (e: MouseEvent) => {
      e.preventDefault()
      const hasSelection = term.hasSelection()
      const items = [
        ...(hasSelection
          ? [{ key: 'copy', label: '复制', icon: <Copy size={14} /> }]
          : []),
        { key: 'paste', label: '粘贴', icon: <Clipboard size={14} /> },
      ]
      useCtxStore.getState().open({
        x: e.clientX,
        y: e.clientY,
        items,
        onPick: async (key: string) => {
          if (key === 'copy' && hasSelection) {
            await window.api.clipboardWriteText(term.getSelection())
            term.clearSelection()
          } else if (key === 'paste') {
            await doPaste()
          }
        },
      })
    }
    el.addEventListener('contextmenu', onContextMenu)

    return () => {
      el.removeEventListener('contextmenu', onContextMenu)
      offData()
      dataSub.dispose()
      resizeSub.dispose()
      ro.disconnect()
      term.dispose()
      termRef.current = null
      fitRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId])

  // 设置/主题热更新（不销毁终端）
  useEffect(() => {
    const term = termRef.current
    if (!term) return
    term.options.fontFamily = ts.fontFamily
    term.options.fontSize = ts.fontSize
    term.options.cursorStyle = ts.cursorStyle
    term.options.cursorBlink = ts.cursorBlink
    term.options.scrollback = ts.scrollback
    term.options.theme = getTerminalTheme(theme)
    fitRef.current?.fit()
  }, [theme, ts])

  return <div ref={hostRef} className="absolute inset-0 p-1.5" />
}
