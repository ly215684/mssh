import { useEffect, useRef } from 'react'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { DEFAULT_HIGHLIGHT_PALETTE } from '@shared/types'
import { useAppStore } from '../../stores/appStore'
import { useSessionStore } from '../../stores/sessionStore'
import { getTerminalAccent, getTerminalTheme } from '../../theme/themes'
import { applyCdCommand } from '../../utils/shellPath'
import { DEFAULT_HIGHLIGHT_KEYWORDS, TerminalHighlighter } from '../../utils/terminalHighlight'
import { Clipboard, Copy } from 'lucide-react'
import { useCtxStore } from '../../components/ui/ContextMenu'

/** 关键词集合（模块级复用，避免每次渲染重建） */
const HIGHLIGHT_KEYWORDS = new Set(DEFAULT_HIGHLIGHT_KEYWORDS)

interface TermProps {
  /** SSH 会话 id；变化时重建终端（重连场景） */
  sessionId: string
  /** 连接 id：用于把终端当前目录同步给 SFTP 远程面板 */
  connectionId: string
  /** 当前连接主机名：命中时固定使用主题强调色高亮 */
  host: string
}

/** xterm.js 封装：数据流、自适应、主题/设置热更新、右键复制粘贴、cwd 跟踪 */
export function Term({ sessionId, connectionId, host }: TermProps) {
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

    // 关键词高亮：SSH 数据经着色器处理后写入终端（配置实时读取，支持热更新）
    // 关键词集合 = 内置常见命令 + 用户自定义（按数组引用缓存，避免每次写入重建）
    let kwCache: { ref: string[] | undefined; set: Set<string> } | null = null
    const resolveKeywords = (user: string[] | undefined): Set<string> => {
      if (kwCache && kwCache.ref === user) return kwCache.set
      const set = new Set(HIGHLIGHT_KEYWORDS)
      for (const k of user ?? []) {
        const v = k.trim().toLowerCase()
        if (v) set.add(v)
      }
      kwCache = { ref: user, set }
      return set
    }
    const highlighter = new TerminalHighlighter(
      s => term.write(s),
      () => {
        const st = useAppStore.getState().settings
        const hl = st.terminal.highlight
        return {
          enabled: hl.enabled,
          host,
          accent: getTerminalAccent(st.theme),
          keywords: resolveKeywords(hl.keywords),
          palette: hl.palette && hl.palette.length > 0 ? hl.palette : DEFAULT_HIGHLIGHT_PALETTE,
        }
      },
    )

    const offData = window.api.onSshData(sessionId, d => highlighter.push(d))

    // 跟踪终端当前目录：优先 OSC 7（shell 主动上报），否则解析输入的 cd 命令
    const oscSub = term.parser.registerOscHandler(7, data => {
      const m = /^file:\/\/[^/]*(\/.*)$/.exec(data)
      if (m) {
        try {
          useSessionStore.getState().setRemoteCwd(connectionId, decodeURIComponent(m[1]))
        } catch {
          // 非法 URI 时忽略
        }
      }
      return true
    })

    let lineBuf = ''
    const commitLine = () => {
      const st = useSessionStore.getState()
      const next = applyCdCommand(
        lineBuf,
        st.remoteCwd[connectionId] ?? '',
        st.remoteHome[connectionId] ?? '',
      )
      lineBuf = ''
      if (next) st.setRemoteCwd(connectionId, next)
    }
    const trackInput = (d: string) => {
      // 全屏程序（vim / less / tmux 等）走 alternate buffer，输入不是 shell 命令
      if (term.buffer.active.type === 'alternate') {
        lineBuf = ''
        return
      }
      for (const ch of d) {
        if (ch === '\r' || ch === '\n') commitLine()
        else if (ch === '\x7f') lineBuf = lineBuf.slice(0, -1)
        else if (ch === '\x03' || ch === '\x15') lineBuf = ''
        else if (ch >= ' ') lineBuf += ch
      }
    }

    const dataSub = term.onData(d => {
      trackInput(d)
      window.api.sshWrite(sessionId, d)
    })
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
      highlighter.dispose()
      oscSub.dispose()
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
