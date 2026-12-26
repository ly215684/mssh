import { ChevronDown } from 'lucide-react'
import { DEFAULT_TOOLBAR_ITEMS, type SessionTab, type ToolbarItemId } from '@shared/types'
import { useAppStore } from '../stores/appStore'
import { useSessionStore, type ToolPanelId } from '../stores/sessionStore'
import { useT } from '../i18n/I18nProvider'
import { Tooltip } from '../components/ui'
import { TOOLBAR_META } from '../pages/terminal/toolbarMeta'
import { SftpView } from '../pages/sftp/SftpView'
import { DockerView } from '../pages/docker/DockerView'
import { CronView } from '../pages/cron/CronView'
import { MonitorView } from '../pages/monitor/MonitorView'
import { FirewallView } from '../pages/firewall/FirewallView'
import { SystemView } from '../pages/system/SystemView'

/** 下栏功能面板：原工具栏按钮改为页签（AI 仍为终端右侧悬浮面板） */
export function ToolPane({ tab, height }: { tab: SessionTab; height: number }) {
  const t = useT()
  const toolbarItems = useAppStore(s => s.settings.toolbar?.items) ?? DEFAULT_TOOLBAR_ITEMS
  const panel = useSessionStore(s => s.toolPanels[tab.connectionId] ?? 'sftp')
  const setToolPanel = useSessionStore(s => s.setToolPanel)
  const setToolPaneOpen = useSessionStore(s => s.setToolPaneOpen)

  const items = toolbarItems.filter(it => it.enabled && it.id !== 'ai')
  const active: ToolPanelId | undefined = items.some(it => it.id === panel)
    ? (panel as ToolPanelId)
    : (items[0]?.id as ToolPanelId | undefined)
  if (!active) return null

  return (
    <div
      className="flex flex-col bg-panel border-t border-bd shrink-0 min-h-0"
      style={{ height }}
    >
      <div className="flex items-center gap-1 h-9 px-2 border-b border-bd shrink-0">
        {items.map(it => {
          const meta = TOOLBAR_META[it.id as ToolbarItemId]
          const Icon = meta.icon
          const on = it.id === active
          return (
            <button
              key={it.id}
              onClick={() => setToolPanel(tab.connectionId, it.id as ToolPanelId)}
              className={`flex items-center gap-1.5 h-7 px-2.5 rounded-md text-xs whitespace-nowrap transition-colors ${
                on
                  ? 'bg-accent-dim text-accent font-medium'
                  : 'text-dim hover:text-fg hover:bg-hover'
              }`}
            >
              <Icon size={14} />
              <span>{t(meta.labelKey)}</span>
            </button>
          )
        })}
        <div className="flex-1" />
        <Tooltip placement="bottom" label={t('term.hidePanel')}>
          <button
            onClick={() => setToolPaneOpen(tab.connectionId, false)}
            className="size-7 flex items-center justify-center rounded-md text-dim hover:text-fg hover:bg-hover transition-colors"
          >
            <ChevronDown size={15} />
          </button>
        </Tooltip>
      </div>
      <div className="flex-1 min-h-0 relative">
        <ToolPanelBody tab={tab} panel={active} />
      </div>
    </div>
  )
}

/** 面板内容：SFTP 常驻以保留路径/选中状态，其余功能仅在使用时挂载 */
function ToolPanelBody({ tab, panel }: { tab: SessionTab; panel: ToolPanelId }) {
  return (
    <>
      <div className={`absolute inset-0 ${panel === 'sftp' ? '' : 'hidden'}`}>
        <SftpView key={`${tab.id}-sftp`} tab={tab} />
      </div>
      {panel !== 'sftp' && <div className="absolute inset-0">{renderTool(tab, panel)}</div>}
    </>
  )
}

function renderTool(tab: SessionTab, panel: Exclude<ToolPanelId, 'sftp'>) {
  const key = `${tab.id}-${panel}`
  switch (panel) {
    case 'docker':
      return <DockerView key={key} tab={tab} />
    case 'cron':
      return <CronView key={key} tab={tab} />
    case 'monitor':
      return <MonitorView key={key} tab={tab} />
    case 'firewall':
      return <FirewallView key={key} tab={tab} />
    default:
      return <SystemView key={key} tab={tab} />
  }
}