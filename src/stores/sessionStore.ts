import { create } from 'zustand'
import type { SessionTab, SshSessionInfo, ToolbarItemId } from '@shared/types'
import { useConnStore } from './connStore'
import { useAppStore } from './appStore'
import { errorAlert, message } from '../components/ui'
import { getGlobalT } from '../i18n/I18nProvider'

export type ConnSessionStatus = 'connecting' | 'connected' | 'closed' | 'error'

/** 下栏功能面板（不含 AI，AI 仍是终端页右侧悬浮面板） */
export type ToolPanelId = Exclude<ToolbarItemId, 'ai'>

/** 每个连接共享一个 SSH 会话（终端与文件传输等面板共用） */
interface ConnSession {
  sshSessionId: string | null
  info: SshSessionInfo | null
  status: ConnSessionStatus
  error?: string
  /** 自动重连：即将/正在进行的重试序号（1 起）；undefined = 未在自动重连 */
  retryAttempt?: number
}

interface SessionState {
  /** 连接页（一个连接一个页面，不再按功能拆标签） */
  tabs: SessionTab[]
  activeTabId: string | null
  /** key: connectionId */
  connSessions: Record<string, ConnSession>
  /** 每个连接页下栏当前功能面板 */
  toolPanels: Record<string, ToolPanelId>
  /** 每个连接页下栏是否展开 */
  toolPaneOpen: Record<string, boolean>
  /** 终端当前工作目录（SFTP 远程面板跟随终端，key: connectionId） */
  remoteCwd: Record<string, string>
  /** 远端家目录（解析 cd ~ 用，key: connectionId） */
  remoteHome: Record<string, string>
  openTerminal: (connectionId: string) => Promise<void>
  openVnc: (connectionId: string) => Promise<void>
  /** 切换下栏功能面板（会自动展开下栏） */
  setToolPanel: (connectionId: string, panel: ToolPanelId) => void
  setToolPaneOpen: (connectionId: string, open: boolean) => void
  /** 记录终端当前目录（SFTP 远程面板据此跟随） */
  setRemoteCwd: (connectionId: string, dir: string) => void
  /** 记录远端家目录（连接建立后调用，同时作为初始 cwd） */
  setRemoteHome: (connectionId: string, home: string) => void
  closeTab: (tabId: string) => void
  setActive: (tabId: string) => void
  reconnect: (connectionId: string) => Promise<void>
  disconnect: (connectionId: string) => Promise<void>
  /** SSH 会话退出（主进程事件回调）；reason 为可读断开原因 */
  markClosed: (connectionId: string, reason?: string) => void
  /** 恢复上次会话布局 */
  restore: (tabs: SessionTab[], activeTabId: string | null) => Promise<void>
  saveLayout: () => void
  /** 停止自动重连（保留 closed 状态，可手动重连） */
  stopRetry: (connectionId: string) => void
}

async function ensureSession(
  get: () => SessionState,
  set: (partial: Partial<SessionState> | ((s: SessionState) => Partial<SessionState>)) => void,
  connectionId: string,
): Promise<string | null> {
  const state = get()
  const existing = state.connSessions[connectionId]
  if (existing && (existing.status === 'connected' || existing.status === 'connecting')) {
    return existing.sshSessionId
  }
  // 手动连接优先：取消进行中的自动重连，避免双重连接
  if (existing?.retryAttempt !== undefined) {
    clearRetryTimer(connectionId)
  }

  const connection = useConnStore.getState().getConnection(connectionId)
  if (!connection) return null

  // 置为 connecting
  set(s => ({
    connSessions: {
      ...s.connSessions,
      [connectionId]: { sshSessionId: null, info: null, status: 'connecting' },
    },
  }))

  try {
    const info = await window.api.sshConnect(connection, useAppStore.getState().settings.ssh)
    set(s => ({
      connSessions: {
        ...s.connSessions,
        [connectionId]: { sshSessionId: info.sessionId, info, status: 'connected' },
      },
    }))
    bindSession(connectionId, info.sessionId)
    seedRemoteHome(connectionId, info.sessionId)
    return info.sessionId
  } catch (e) {
    set(s => ({
      connSessions: {
        ...s.connSessions,
        [connectionId]: {
          sshSessionId: null,
          info: null,
          status: 'error',
          error: e instanceof Error ? e.message : String(e),
        },
      },
    }))
    void errorAlert(getGlobalT()('term.connFailedTitle'), e)
    return null
  }
}

/** 自动重连：最多尝试次数与退避间隔（5s 起、翻倍、上限 60s） */
export const SSH_RETRY_MAX_ATTEMPTS = 10
function retryDelay(attempt: number): number {
  return Math.min(5000 * 2 ** (attempt - 1), 60000)
}

const retryTimers = new Map<string, ReturnType<typeof setTimeout>>()

function clearRetryTimer(connectionId: string) {
  const timer = retryTimers.get(connectionId)
  if (timer) clearTimeout(timer)
  retryTimers.delete(connectionId)
}

function patchConnSession(connectionId: string, patch: Partial<ConnSession>) {
  useSessionStore.setState(s => {
    const cur = s.connSessions[connectionId]
    if (!cur) return {}
    return {
      connSessions: { ...s.connSessions, [connectionId]: { ...cur, ...patch } },
    }
  })
}

/** sessionId → connectionId 反向索引（onAnySshExit O(1) 查找） */
const sessionOwners = new Map<string, string>()

/** 记录新建立的 SSH 会话归属 */
function bindSession(connectionId: string, sessionId: string) {
  sessionOwners.set(sessionId, connectionId)
}

/** 连接的会话条目被移除时，清理其所有反向索引 */
function unbindConnection(connectionId: string) {
  for (const [sid, cid] of sessionOwners) {
    if (cid === connectionId) sessionOwners.delete(sid)
  }
}

/** 连接建立后读取远端家目录：作为终端初始 cwd，SFTP 远程面板据此定位 */
function seedRemoteHome(connectionId: string, sessionId: string) {
  const proto = useConnStore.getState().getConnection(connectionId)?.protocol ?? 'ssh'
  if (proto !== 'ssh') return
  window.api
    .sftpHome(sessionId)
    .then(home => {
      if (home) useSessionStore.getState().setRemoteHome(connectionId, home)
    })
    .catch(() => {
      // SFTP 子系统不可用时忽略，远程面板回落到根目录
    })
}

/** 排定第 attempt 次重试；超过上限则放弃（回到手动重连） */
function scheduleRetry(connectionId: string, attempt: number) {
  clearRetryTimer(connectionId)
  if (attempt > SSH_RETRY_MAX_ATTEMPTS) {
    patchConnSession(connectionId, { retryAttempt: undefined })
    return
  }
  patchConnSession(connectionId, { retryAttempt: attempt })
  retryTimers.set(
    connectionId,
    setTimeout(() => void attemptReconnect(connectionId, attempt), retryDelay(attempt)),
  )
}

/** 单次重连尝试：静默进行（不弹错误弹窗），失败后继续退避 */
async function attemptReconnect(connectionId: string, attempt: number) {
  const cs = useSessionStore.getState().connSessions[connectionId]
  // 已被取消 / 手动接管 / 标签已全部关闭
  if (!cs || cs.retryAttempt === undefined || cs.status !== 'closed') return
  const connection = useConnStore.getState().getConnection(connectionId)
  if (!connection) return

  patchConnSession(connectionId, { status: 'connecting', error: undefined })
  try {
    const info = await window.api.sshConnect(connection, useAppStore.getState().settings.ssh)
    patchConnSession(connectionId, {
      sshSessionId: info.sessionId,
      info,
      status: 'connected',
      retryAttempt: undefined,
    })
    bindSession(connectionId, info.sessionId)
    seedRemoteHome(connectionId, info.sessionId)
    clearRetryTimer(connectionId)
  } catch (e) {
    patchConnSession(connectionId, {
      sshSessionId: null,
      info: null,
      status: 'closed',
      error: e instanceof Error ? e.message : String(e),
    })
    scheduleRetry(connectionId, attempt + 1)
  }
}

/** 全局订阅 SSH 退出事件：标签卸载时也不丢事件，并触发自动重连 */
let sshEventsBound = false
export function initSshEvents() {
  if (sshEventsBound) return
  sshEventsBound = true
  window.api.onAnySshExit((sessionId, reason) => {
    const { markClosed } = useSessionStore.getState()
    const connectionId = sessionOwners.get(sessionId)
    if (connectionId) markClosed(connectionId, reason)
  })
  // X11 转发：本地 X 服务器不可达时提示（主进程已按会话去重）
  window.api.onSshX11Error((_sessionId, target) => {
    message.warning(getGlobalT()('term.x11LocalFailed', { target }))
  })
}

/** 会话标签 store：标签生命周期 + SSH 连接生命周期 */
export const useSessionStore = create<SessionState>((set, get) => ({
  tabs: [],
  activeTabId: null,
  connSessions: {},
  toolPanels: {},
  toolPaneOpen: {},
  remoteCwd: {},
  remoteHome: {},

  openTerminal: async connectionId => {
    // VNC 连接无文本终端，分流到 VNC 画面页
    const proto = useConnStore.getState().getConnection(connectionId)?.protocol
    if (proto === 'vnc') return get().openVnc(connectionId)
    // 已存在连接页则直接激活
    const existed = get().tabs.find(t => t.connectionId === connectionId)
    if (existed) {
      set({ activeTabId: existed.id })
      get().saveLayout()
      return
    }
    const tabId = `${connectionId}-term`
    await ensureSession(get, set, connectionId)
    const connName = useConnStore.getState().getConnection(connectionId)?.name ?? 'SSH'
    set(s => {
      if (s.tabs.some(t => t.id === tabId)) return {}
      return {
        tabs: [...s.tabs, { id: tabId, connectionId, type: 'terminal', title: connName }],
        activeTabId: tabId,
        // 连接即默认展开下栏并打开文件传输
        toolPanels: { ...s.toolPanels, [connectionId]: s.toolPanels[connectionId] ?? 'sftp' },
        toolPaneOpen: { ...s.toolPaneOpen, [connectionId]: true },
      }
    })
    get().saveLayout()
  },

  openVnc: async connectionId => {
    const existed = get().tabs.find(t => t.connectionId === connectionId)
    if (existed) {
      set({ activeTabId: existed.id })
      get().saveLayout()
      return
    }
    const tabId = `${connectionId}-vnc`
    await ensureSession(get, set, connectionId)
    const connName = useConnStore.getState().getConnection(connectionId)?.name ?? 'VNC'
    set(s => {
      if (s.tabs.some(t => t.id === tabId)) return {}
      return {
        tabs: [...s.tabs, { id: tabId, connectionId, type: 'vnc', title: connName }],
        activeTabId: tabId,
      }
    })
    get().saveLayout()
  },

  setToolPanel: (connectionId, panel) => {
    set(s => ({
      toolPanels: { ...s.toolPanels, [connectionId]: panel },
      toolPaneOpen: { ...s.toolPaneOpen, [connectionId]: true },
    }))
  },

  setToolPaneOpen: (connectionId, open) => {
    set(s => ({ toolPaneOpen: { ...s.toolPaneOpen, [connectionId]: open } }))
  },

  setRemoteCwd: (connectionId, dir) => {
    set(s => ({ remoteCwd: { ...s.remoteCwd, [connectionId]: dir } }))
  },

  setRemoteHome: (connectionId, home) => {
    set(s => ({
      remoteHome: { ...s.remoteHome, [connectionId]: home },
      // 新会话的初始 cwd 即家目录
      remoteCwd: { ...s.remoteCwd, [connectionId]: home },
    }))
  },

  closeTab: tabId => {
    const tab = get().tabs.find(t => t.id === tabId)
    if (!tab) return
    const tabs = get().tabs.filter(t => t.id !== tabId)

    // 同连接的所有标签都关闭时断开 SSH
    const stillUsed = tabs.some(t => t.connectionId === tab.connectionId)
    const patch: Partial<SessionState> = { tabs }
    if (get().activeTabId === tabId) {
      const idx = get().tabs.findIndex(t => t.id === tabId)
      patch.activeTabId = tabs[Math.min(idx, tabs.length - 1)]?.id ?? null
    }
    set(patch)

    if (!stillUsed) {
      const session = get().connSessions[tab.connectionId]
      if (session?.sshSessionId) {
        window.api.sshDisconnect(session.sshSessionId)
      }
      clearRetryTimer(tab.connectionId)
      set(s => {
        const connSessions = { ...s.connSessions }
        delete connSessions[tab.connectionId]
        const toolPanels = { ...s.toolPanels }
        delete toolPanels[tab.connectionId]
        const toolPaneOpen = { ...s.toolPaneOpen }
        delete toolPaneOpen[tab.connectionId]
        const remoteCwd = { ...s.remoteCwd }
        delete remoteCwd[tab.connectionId]
        const remoteHome = { ...s.remoteHome }
        delete remoteHome[tab.connectionId]
        return { connSessions, toolPanels, toolPaneOpen, remoteCwd, remoteHome }
      })
      unbindConnection(tab.connectionId)
    }
    get().saveLayout()
  },

  setActive: tabId => {
    set({ activeTabId: tabId })
    get().saveLayout()
  },

  reconnect: async connectionId => {
    clearRetryTimer(connectionId)
    const session = get().connSessions[connectionId]
    if (session?.sshSessionId) {
      window.api.sshDisconnect(session.sshSessionId)
    }
    set(s => {
      const connSessions = { ...s.connSessions }
      delete connSessions[connectionId]
      return { connSessions }
    })
    unbindConnection(connectionId)
    await ensureSession(get, set, connectionId)
  },

  disconnect: async connectionId => {
    clearRetryTimer(connectionId)
    const session = get().connSessions[connectionId]
    if (session?.sshSessionId) {
      window.api.sshDisconnect(session.sshSessionId)
    }

    // 关闭该连接页面（终端 / VNC）
    const allTabs = get().tabs
    const remaining = allTabs.filter(t => t.connectionId !== connectionId)
    const connSessions = { ...get().connSessions }
    delete connSessions[connectionId]
    const toolPanels = { ...get().toolPanels }
    delete toolPanels[connectionId]
    const toolPaneOpen = { ...get().toolPaneOpen }
    delete toolPaneOpen[connectionId]
    const remoteCwd = { ...get().remoteCwd }
    delete remoteCwd[connectionId]
    const remoteHome = { ...get().remoteHome }
    delete remoteHome[connectionId]
    const patch: Partial<SessionState> = {
      tabs: remaining,
      connSessions,
      toolPanels,
      toolPaneOpen,
      remoteCwd,
      remoteHome,
    }

    const activeTabId = get().activeTabId
    if (activeTabId && allTabs.some(t => t.id === activeTabId && t.connectionId === connectionId)) {
      const idx = allTabs.findIndex(t => t.id === activeTabId)
      patch.activeTabId = remaining[Math.min(idx, remaining.length - 1)]?.id ?? null
    }

    set(patch)
    unbindConnection(connectionId)
    get().saveLayout()
  },

  markClosed: (connectionId, reason) => {
    const autoReconnect = useAppStore.getState().settings.ssh.autoReconnect
    // 清理该会话的反向索引（断开后原 sessionId 失效）
    const closed = get().connSessions[connectionId]
    if (closed?.sshSessionId) sessionOwners.delete(closed.sshSessionId)
    set(s => {
      const cur = s.connSessions[connectionId]
      if (!cur || cur.status === 'closed') return {}
      return {
        connSessions: {
          ...s.connSessions,
          [connectionId]: {
            sshSessionId: null,
            info: null,
            status: 'closed',
            // 断开原因（心跳超时/连接重置/服务器端退出等），供界面展示
            error: reason,
            // 意外退出：按设置进入自动重连流程
            retryAttempt: autoReconnect ? 0 : undefined,
          },
        },
      }
    })
    if (autoReconnect) scheduleRetry(connectionId, 1)
  },

  stopRetry: connectionId => {
    clearRetryTimer(connectionId)
    patchConnSession(connectionId, { retryAttempt: undefined })
  },

  restore: async (tabs, activeTabId) => {
    // 旧布局可能包含同连接的多个功能标签：只恢复连接页，并沿用其最后的功能面板
    const toolByConn = new Map<string, ToolPanelId>()
    const restored = new Set<string>()
    for (const tab of tabs) {
      const connectionId = tab.connectionId
      // 兼容旧版本遗留的无连接全局工具标签（如早期 AI 标签）
      if (!connectionId) continue
      if (tab.type !== 'terminal' && tab.type !== 'vnc') {
        toolByConn.set(connectionId, tab.type as ToolPanelId)
      }
      if (restored.has(connectionId)) continue
      restored.add(connectionId)
      if (tab.type === 'vnc') await get().openVnc(connectionId)
      else await get().openTerminal(connectionId)
    }
    for (const [connectionId, panel] of toolByConn) {
      if (get().tabs.some(t => t.connectionId === connectionId)) {
        get().setToolPanel(connectionId, panel)
      }
    }
    const activeConnId = tabs.find(t => t.id === activeTabId)?.connectionId
    const page = activeConnId ? get().tabs.find(t => t.connectionId === activeConnId) : undefined
    if (page) set({ activeTabId: page.id })
    get().saveLayout()
  },

  saveLayout: () => {
    const { tabs, activeTabId } = get()
    window.api.saveLayout({ tabs, activeTabId })
  },
}))

/** 获取连接会话（供组件 hooks 使用） */
export function useConnSession(connectionId: string): ConnSession | undefined {
  return useSessionStore(s => s.connSessions[connectionId])
}
