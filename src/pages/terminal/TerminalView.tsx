import { Bot, ChevronDown, ChevronUp, Power } from 'lucide-react'
import { DEFAULT_TOOLBAR_ITEMS, type SessionTab } from '@shared/types'
import { useAppStore } from '../../stores/appStore'
import { useConnStore } from '../../stores/connStore'
import { useSessionStore, SSH_RETRY_MAX_ATTEMPTS } from '../../stores/sessionStore'
import { useUiStore } from '../../stores/uiStore'
import { useT } from '../../i18n/I18nProvider'
import { Term } from './Terminal'
import { Spinner, Tooltip } from '../../components/ui'

const BTN_CLASS = 'size-7 flex items-center justify-center rounded-md transition-colors'

/** 上栏：终端顶栏（连接信息 + AI / 下栏开关 / 断开）+ xterm 终端 */
export function TerminalView({ tab }: { tab: SessionTab }) {
  const t = useT()
  const conn = useConnStore(s => s.connections.find(c => c.id === tab.connectionId))
  const connSession = useSessionStore(s => s.connSessions[tab.connectionId])
  const reconnect = useSessionStore(s => s.reconnect)
  const stopRetry = useSessionStore(s => s.stopRetry)
  const disconnect = useSessionStore(s => s.disconnect)
  const paneOpen = useSessionStore(s => s.toolPaneOpen[tab.connectionId] ?? true)
  const setToolPaneOpen = useSessionStore(s => s.setToolPaneOpen)
  const aiPanelOpen = useUiStore(s => s.aiPanelOpen)
  const toggleAiPanel = useUiStore(s => s.toggleAiPanel)
  const toolbarItems = useAppStore(s => s.settings.toolbar?.items) ?? DEFAULT_TOOLBAR_ITEMS

  if (!conn) return null

  const status = connSession?.status
  const sessionId = connSession?.sshSessionId ?? null
  // Telnet 无文本工具栏能力（SFTP / Docker 等）
  const canUseTools = (conn.protocol ?? 'ssh') !== 'telnet'
  const aiEnabled = toolbarItems.some(it => it.id === 'ai' && it.enabled)

  return (
    <div className="flex flex-col flex-1 min-h-0 bg-term-bg">
      {/* 顶栏：连接信息 + 右侧操作（AI 助手仍为右侧悬浮面板） */}
      <div className="flex items-center gap-2 h-9 px-3 bg-term-bar border-b border-bd shrink-0">
        <span className="text-xs font-mono text-fg">
          {conn.username && <>{conn.username}@</>}
          {conn.host}
          <span className="text-dim">:{conn.port}</span>
        </span>
        <div className="flex-1" />
        {aiEnabled && (
          <Tooltip placement="bottom" label={t('term.ai')}>
            <button
              onClick={toggleAiPanel}
              className={`${BTN_CLASS} ${
                aiPanelOpen
                  ? 'bg-accent-dim text-accent'
                  : 'text-dim hover:text-accent hover:bg-accent-dim'
              }`}
            >
              <Bot size={15} />
            </button>
          </Tooltip>
        )}
        {canUseTools && (
          <Tooltip placement="bottom" label={paneOpen ? t('term.hidePanel') : t('term.showPanel')}>
            <button
              onClick={() => setToolPaneOpen(tab.connectionId, !paneOpen)}
              className={`${BTN_CLASS} text-dim hover:text-fg hover:bg-hover`}
            >
              {paneOpen ? <ChevronDown size={15} /> : <ChevronUp size={15} />}
            </button>
          </Tooltip>
        )}
        <Tooltip placement="bottom" label={t('term.disconnect')}>
          <button
            onClick={() => disconnect(tab.connectionId)}
            className={`${BTN_CLASS} text-dim hover:text-danger hover:bg-danger/10`}
          >
            <Power size={15} />
          </button>
        </Tooltip>
      </div>

      {/* 终端区域：底色与终端一致，避免内边距/列宽取整处露出灰色间隙 */}
      <div className="flex-1 relative min-h-0 bg-term-bg">
        {status === 'connecting' && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 text-dim">
            <Spinner size={22} />
            <div className="text-xs">
              {connSession?.retryAttempt !== undefined
                ? t('term.autoRetrying', {
                    n: connSession.retryAttempt,
                    max: SSH_RETRY_MAX_ATTEMPTS,
                  })
                : t('term.connecting', { target: `${conn.host}:${conn.port}` })}
            </div>
          </div>
        )}

        {sessionId && status === 'connected' && (
          <Term key={sessionId} sessionId={sessionId} connectionId={tab.connectionId} host={conn.host} />
        )}

        {(status === 'error' || status === 'closed') && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3">
            <div className="text-sm text-danger">{t('term.connClosed')}</div>
            {connSession?.error && (
              <div className="text-xs text-faint max-w-md text-center break-all selectable">
                {connSession.error}
              </div>
            )}
            {connSession?.retryAttempt !== undefined ? (
              <>
                <div className="text-xs text-dim">
                  {t('term.autoRetrying', {
                    n: connSession.retryAttempt,
                    max: SSH_RETRY_MAX_ATTEMPTS,
                  })}
                </div>
                <button
                  onClick={() => stopRetry(tab.connectionId)}
                  className="mt-1 text-xs text-dim hover:text-fg hover:underline"
                >
                  {t('term.stopRetry')}
                </button>
              </>
            ) : (
              <button
                onClick={() => reconnect(tab.connectionId)}
                className="mt-1 text-xs text-accent hover:underline"
              >
                {t('term.reconnect')}
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  )
}