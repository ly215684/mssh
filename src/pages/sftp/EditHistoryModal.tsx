import { useEffect, useRef, useState } from 'react'
import { RotateCcw, Trash2 } from 'lucide-react'
import { Button, Empty, Modal, Spinner, confirm, errorAlert } from '../../components/ui'
import { useT } from '../../i18n/I18nProvider'
import { getGlobalT } from '../../i18n/I18nProvider'
import { useAppStore } from '../../stores/appStore'
import { monaco, detectLanguage, getMonacoTheme } from '../../utils/monaco'
import type { EditHistoryEntry } from '../../../electron/shared/types'

interface EditHistoryModalProps {
  open: boolean
  sessionId: string | null
  /** 远程文件路径 */
  path: string
  /** 编辑器当前内容（diff 右侧） */
  currentContent: string
  /** 恢复历史版本到编辑器（不直接写远端） */
  onRestore: (content: string) => void
  onClose: () => void
}

/** 字节数 → 可读大小 */
function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function formatTime(ms: number) {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/**
 * 远程文件编辑历史（仅本机版本快照）
 * - 每次保存前的内容由主进程留存，这里列出历史版本
 * - 选中版本后用 Monaco DiffEditor 与编辑器当前内容对比
 * - 恢复只写回编辑器（标记未保存），由用户确认后保存，避免误覆盖远端
 */
export function EditHistoryModal({
  open,
  sessionId,
  path,
  currentContent,
  onRestore,
  onClose,
}: EditHistoryModalProps) {
  const t = useT()
  const theme = useAppStore(s => s.settings.theme)

  const [entries, setEntries] = useState<EditHistoryEntry[]>([])
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [listLoading, setListLoading] = useState(false)
  const [contentLoading, setContentLoading] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [preview, setPreview] = useState<string | null>(null)

  const containerRef = useRef<HTMLDivElement>(null)
  const diffRef = useRef<monaco.editor.IStandaloneDiffEditor | null>(null)
  /** diff 当前使用的两个 model，切换版本时先解绑再销毁 */
  const modelsRef = useRef<{
    original: monaco.editor.ITextModel
    modified: monaco.editor.ITextModel
  } | null>(null)
  /** 选中版本的请求序号，防止乱序返回覆盖 */
  const reqRef = useRef(0)

  const fileName = path.split('/').pop() ?? path

  // 打开时加载历史版本列表，默认选中最新一条
  useEffect(() => {
    if (!open || !sessionId || !path) return
    let cancelled = false
    setListLoading(true)
    setEntries([])
    setSelectedId(null)
    setPreview(null)
    void window.api
      .sftpHistoryList(sessionId, path)
      .then(list => {
        if (cancelled) return
        setEntries(list)
        setSelectedId(list[0]?.id ?? null)
      })
      .catch(e => {
        if (!cancelled) void errorAlert(getGlobalT()('editor.historyOpFailed'), e)
      })
      .finally(() => {
        if (!cancelled) setListLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open, sessionId, path])

  // 读取选中版本内容
  useEffect(() => {
    if (!open || !sessionId || !path || !selectedId) {
      setPreview(null)
      return
    }
    const seq = ++reqRef.current
    setContentLoading(true)
    void window.api
      .sftpHistoryRead(sessionId, path, selectedId)
      .then(text => {
        if (seq === reqRef.current) setPreview(text)
      })
      .catch(e => {
        if (seq === reqRef.current) {
          setPreview(null)
          void errorAlert(getGlobalT()('editor.historyOpFailed'), e)
        }
      })
      .finally(() => {
        if (seq === reqRef.current) setContentLoading(false)
      })
  }, [open, sessionId, path, selectedId])

  // 创建 / 销毁 diff 编辑器（打开期间只创建一次）
  useEffect(() => {
    if (!open || !containerRef.current) return
    const diff = monaco.editor.createDiffEditor(containerRef.current, {
      theme: getMonacoTheme(theme),
      automaticLayout: true,
      readOnly: true,
      renderSideBySide: true,
      ignoreTrimWhitespace: false,
      scrollBeyondLastLine: false,
      minimap: { enabled: false },
      fontSize: 13,
      fontFamily: "var(--font-mono)",
      scrollbar: { verticalScrollbarSize: 10, horizontalScrollbarSize: 10 },
    })
    diffRef.current = diff
    return () => {
      diff.setModel(null)
      diff.dispose()
      diffRef.current = null
      modelsRef.current?.original.dispose()
      modelsRef.current?.modified.dispose()
      modelsRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  // 版本内容或编辑器内容变化时重建 diff（左：历史版本，右：当前内容）
  useEffect(() => {
    const diff = diffRef.current
    if (!open || !diff) return
    const prev = modelsRef.current
    if (preview === null) {
      diff.setModel(null)
      prev?.original.dispose()
      prev?.modified.dispose()
      modelsRef.current = null
      return
    }
    const language = detectLanguage(fileName)
    const original = monaco.editor.createModel(preview, language)
    const modified = monaco.editor.createModel(currentContent, language)
    diff.setModel({ original, modified })
    prev?.original.dispose()
    prev?.modified.dispose()
    modelsRef.current = { original, modified }
  }, [open, preview, currentContent, fileName])

  // 主题切换
  useEffect(() => {
    if (diffRef.current) {
      monaco.editor.setTheme(getMonacoTheme(theme))
    }
  }, [theme])

  const handleClear = async () => {
    if (!sessionId || !path || clearing) return
    const ok = await confirm({
      title: t('editor.historyTitle'),
      content: t('editor.historyClearConfirm'),
      okText: t('editor.historyClear'),
      danger: true,
    })
    if (!ok) return
    setClearing(true)
    try {
      await window.api.sftpHistoryClear(sessionId, path)
      setEntries([])
      setSelectedId(null)
      setPreview(null)
    } catch (e) {
      void errorAlert(getGlobalT()('editor.historyOpFailed'), e)
    } finally {
      setClearing(false)
    }
  }

  const handleRestore = () => {
    if (preview === null) return
    onRestore(preview)
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      width={1080}
      title={
        <div className="flex items-center gap-2 min-w-0">
          <span className="shrink-0">{t('editor.historyTitle')}</span>
          <span className="text-xs text-dim font-normal truncate" title={path}>{fileName}</span>
        </div>
      }
      footer={
        <>
          <Button
            variant="ghost"
            size="sm"
            className="mr-auto text-danger"
            icon={<Trash2 size={14} />}
            loading={clearing}
            disabled={entries.length === 0}
            onClick={() => void handleClear()}
          >
            {t('editor.historyClear')}
          </Button>
          <Button variant="secondary" onClick={onClose}>
            {t('common.close')}
          </Button>
          <Button
            variant="primary"
            icon={<RotateCcw size={14} />}
            disabled={preview === null || contentLoading}
            onClick={handleRestore}
          >
            {t('editor.historyRestore')}
          </Button>
        </>
      }
    >
      <div className="flex gap-3">
        {/* 历史版本列表 */}
        <div className="w-52 shrink-0 flex flex-col border border-bd rounded-md overflow-hidden h-[58vh]">
          <div className="h-8 px-2.5 flex items-center border-b border-bd text-[11px] font-medium text-dim shrink-0">
            {t('editor.historyVersion')}（{entries.length}）
          </div>
          <div className="flex-1 min-h-0 overflow-y-auto py-1">
            {listLoading && entries.length === 0 && (
              <div className="flex items-center justify-center py-6">
                <Spinner size={14} />
              </div>
            )}
            {!listLoading && entries.length === 0 && (
              <Empty text={t('editor.historyEmpty')} className="py-8" />
            )}
            {entries.map((e, i) => (
              <button
                key={e.id}
                type="button"
                onClick={() => setSelectedId(e.id)}
                className={`w-full px-2.5 py-1.5 text-left transition-colors ${
                  e.id === selectedId
                    ? 'bg-accent-dim/70 text-accent'
                    : 'text-dim hover:text-fg hover:bg-hover'
                }`}
              >
                <div className="text-xs">{formatTime(e.savedAt)}</div>
                <div className="text-[10px] opacity-80">
                  {entries.length - i} · {formatSize(e.size)}
                </div>
              </button>
            ))}
          </div>
        </div>

        {/* 差异对比 */}
        <div className="flex-1 min-w-0 flex flex-col">
          <div className="h-8 flex items-center px-2 text-[11px] text-faint shrink-0">
            {t('editor.historyDiffHint')}
          </div>
          <div className="relative border border-bd rounded-md overflow-hidden h-[54vh]">
            {contentLoading && (
              <div className="absolute inset-0 flex items-center justify-center bg-elevated/80 z-10">
                <Spinner size={20} />
                <span className="ml-2 text-xs text-dim">{t('common.loading')}</span>
              </div>
            )}
            {selectedId === null && !listLoading && (
              <div className="absolute inset-0 z-10 flex items-center justify-center bg-elevated">
                <Empty text={t('editor.historyEmpty')} />
              </div>
            )}
            <div ref={containerRef} className="w-full h-full" />
          </div>
          <div className="mt-1.5 text-[11px] text-faint">{t('editor.historyHint')}</div>
        </div>
      </div>
    </Modal>
  )
}