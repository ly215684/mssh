import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, RefreshCw, Save, Search, Shield, Trash2 } from 'lucide-react'
import type { SessionTab } from '../../../electron/shared/types'
import { useConnStore } from '../../stores/connStore'
import { useSessionStore } from '../../stores/sessionStore'
import { useT } from '../../i18n/I18nProvider'
import {
  Button,
  Empty,
  Input,
  Select,
  Spinner,
  Switch,
  Tooltip,
  confirm,
  errorAlert,
  message,
} from '../../components/ui'
import {
  PERSIST_UNSUPPORTED_MARK,
  buildAddCommands,
  buildDeleteCommands,
  buildPersistCommands,
  buildPolicyCommand,
  buildToggleCommands,
  normalizePort,
  normalizeSource,
  parseFirewalldListAll,
  parseIptablesS,
  parseNftJson,
  parseNftText,
  parseOsRelease,
  parseToolList,
  parseUfwNumbered,
  parseUfwVerbose,
  pickDefaultBackend,
  type FwAddInput,
  type FwBackend,
  type FwBackendState,
  type FwCommandContext,
  type FwProbe,
  type FwProto,
  type FwRule,
} from './firewall'

const EMPTY_RULES: FwRule[] = []

/** 规则摘要（用于新增确认弹窗） */
function describeRule(action: 'allow' | 'deny', port: string, proto: FwProto, source: string): string {
  const act = action === 'allow' ? 'ALLOW' : 'DENY'
  const p = port ? `${port}/${proto === 'any' ? 'tcp+udp' : proto}` : 'ALL'
  return `${act} ${p}${source ? ` from ${source}` : ''}`
}

/** 防火墙标签页：发行版/后端识别 + 规则管理 */
export function FirewallView({ tab }: { tab: SessionTab }) {
  const t = useT()
  const conn = useConnStore(s => s.connections.find(c => c.id === tab.connectionId))
  const status = useSessionStore(s => s.connSessions[tab.connectionId]?.status)
  const sshSessionId = useSessionStore(
    s => s.connSessions[tab.connectionId]?.sshSessionId ?? null,
  )
  const connError = useSessionStore(s => s.connSessions[tab.connectionId]?.error)
  const reconnect = useSessionStore(s => s.reconnect)

  const sessionId = status === 'connected' ? sshSessionId : null

  const [probe, setProbe] = useState<FwProbe | null>(null)
  const [backend, setBackend] = useState<FwBackend | null>(null)
  const [state, setState] = useState<FwBackendState | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [opLabel, setOpLabel] = useState<string | null>(null)

  const [action, setAction] = useState<'allow' | 'deny'>('allow')
  const [port, setPort] = useState('')
  const [proto, setProto] = useState<FwProto>('tcp')
  const [source, setSource] = useState('')
  const [comment, setComment] = useState('')
  const [query, setQuery] = useState('')

  const backendRef = useRef<FwBackend | null>(null)

  const probeAll = useCallback(async (sid: string): Promise<FwProbe> => {
    const [osRes, uidRes, toolsRes, sudoRes, sysRes] = await Promise.all([
      window.api.sshExec(sid, 'cat /etc/os-release 2>/dev/null'),
      window.api.sshExec(sid, 'id -u 2>/dev/null'),
      window.api.sshExec(
        sid,
        'for c in ufw firewall-cmd nft iptables; do command -v "$c" >/dev/null 2>&1 && echo "$c"; done',
      ),
      window.api.sshExec(sid, 'command -v sudo >/dev/null 2>&1 && echo sudo'),
      window.api.sshExec(sid, 'command -v systemctl >/dev/null 2>&1 && echo yes'),
    ])
    const uid = Number(uidRes.stdout.trim() || '0')
    const hasSudo = sudoRes.stdout.trim() === 'sudo'
    const available = parseToolList(toolsRes.stdout)
    const sudo = uid === 0 ? '' : hasSudo ? 'sudo -n ' : ''
    let canWrite = uid === 0
    if (!canWrite && hasSudo) {
      const r = await window.api.sshExec(sid, 'sudo -n true')
      canWrite = r.code === 0
    }

    const active: Partial<Record<FwBackend, boolean>> = {}
    await Promise.all(
      available.map(async b => {
        try {
          if (b === 'ufw') {
            const r = await window.api.sshExec(sid, `${sudo}LC_ALL=C ufw status 2>&1`)
            active.ufw = /^Status:\s*active\b/m.test(r.stdout)
          } else if (b === 'firewalld') {
            const r = await window.api.sshExec(sid, 'LC_ALL=C firewall-cmd --state 2>&1')
            active.firewalld = r.stdout.trim() === 'running'
          } else if (b === 'nftables') {
            const r = await window.api.sshExec(sid, `${sudo}LC_ALL=C nft list ruleset 2>&1`)
            active.nftables = r.code === 0 && r.stdout.trim().length > 0
          } else {
            const r = await window.api.sshExec(sid, `${sudo}LC_ALL=C iptables -S INPUT 2>&1`)
            active.iptables = r.code === 0 && /^-A INPUT\s/m.test(r.stdout)
          }
        } catch {
          active[b] = false
        }
      }),
    )

    return {
      osName: parseOsRelease(osRes.stdout),
      uid,
      hasSudo,
      canWrite,
      hasSystemctl: sysRes.stdout.trim() === 'yes',
      available,
      active,
    }
  }, [])

  const loadBackend = useCallback(
    async (sid: string, b: FwBackend, sudo: string): Promise<void> => {
      setLoading(true)
      setError(null)
      try {
        let next: FwBackendState
        if (b === 'ufw') {
          const [verbose, numbered] = await Promise.all([
            window.api.sshExec(sid, `${sudo}LC_ALL=C ufw status verbose 2>&1`),
            window.api.sshExec(sid, `${sudo}LC_ALL=C ufw status numbered 2>&1`),
          ])
          if (!/Status:/.test(verbose.stdout)) {
            throw new Error((verbose.stderr || verbose.stdout).trim() || `exit ${verbose.code}`)
          }
          const parsed = parseUfwVerbose(verbose.stdout)
          next = {
            backend: b,
            active: parsed.active,
            defaultPolicy: parsed.defaultPolicy,
            rules: parseUfwNumbered(numbered.stdout),
            raw: [verbose.stdout, numbered.stdout].filter(Boolean).join('\n'),
            structured: true,
          }
        } else if (b === 'firewalld') {
          const [st, zoneRes, list] = await Promise.all([
            window.api.sshExec(sid, 'LC_ALL=C firewall-cmd --state 2>&1'),
            window.api.sshExec(sid, `${sudo}LC_ALL=C firewall-cmd --get-default-zone 2>&1`),
            window.api.sshExec(sid, `${sudo}LC_ALL=C firewall-cmd --list-all 2>&1`),
          ])
          const active = st.stdout.trim() === 'running'
          if (active && list.code !== 0) {
            throw new Error((list.stderr || list.stdout).trim() || `exit ${list.code}`)
          }
          const parsed = parseFirewalldListAll(list.stdout)
          next = {
            backend: b,
            active,
            defaultPolicy: parsed.defaultPolicy,
            zone: parsed.zone || zoneRes.stdout.trim() || undefined,
            rules: active ? parsed.rules : [],
            raw: list.stdout,
            structured: true,
          }
        } else if (b === 'nftables') {
          const [jsonRes, textRes, unitRes] = await Promise.all([
            window.api.sshExec(sid, `${sudo}LC_ALL=C nft -j list ruleset 2>&1`),
            window.api.sshExec(sid, `${sudo}LC_ALL=C nft list ruleset 2>&1`),
            window.api.sshExec(sid, 'systemctl is-active nftables 2>&1'),
          ])
          const jsonParsed = parseNftJson(jsonRes.stdout)
          const parsed = jsonParsed.structured ? jsonParsed : parseNftText(textRes.stdout)
          if (jsonRes.code !== 0 && textRes.code !== 0) {
            throw new Error((textRes.stderr || jsonRes.stderr || textRes.stdout).trim() || `exit ${textRes.code}`)
          }
          next = {
            backend: b,
            active: unitRes.stdout.trim() === 'active' || parsed.rules.length > 0,
            defaultPolicy: parsed.defaultPolicy,
            rules: parsed.rules,
            raw: textRes.stdout,
            structured: parsed.structured,
            nftTarget: parsed.target,
          }
        } else {
          const r = await window.api.sshExec(sid, `${sudo}LC_ALL=C iptables -S INPUT 2>&1`)
          if (r.code !== 0) {
            throw new Error((r.stderr || r.stdout).trim() || `exit ${r.code}`)
          }
          const parsed = parseIptablesS(r.stdout)
          next = {
            backend: b,
            active: true,
            defaultPolicy: parsed.policy,
            rules: parsed.rules,
            raw: r.stdout,
            structured: true,
          }
        }
        backendRef.current = b
        setBackend(b)
        setState(next)
      } catch (e) {
        setState(null)
        setError(e instanceof Error ? e.message : String(e))
      } finally {
        setLoading(false)
      }
    },
    [],
  )

  const reloadAll = useCallback(async (): Promise<void> => {
    if (!sessionId) return
    setLoading(true)
    setError(null)
    try {
      const p = await probeAll(sessionId)
      setProbe(p)
      const sudo = p.uid === 0 ? '' : p.hasSudo ? 'sudo -n ' : ''
      const current = backendRef.current
      const next = current && p.available.includes(current) ? current : pickDefaultBackend(p)
      if (!next) {
        backendRef.current = null
        setBackend(null)
        setState(null)
        return
      }
      await loadBackend(sessionId, next, sudo)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [sessionId, probeAll, loadBackend])

  useEffect(() => {
    if (sessionId) {
      void reloadAll()
    } else {
      setProbe(null)
      setBackend(null)
      setState(null)
      setError(null)
    }
  }, [sessionId, reloadAll])

  const sudo = probe ? (probe.uid === 0 ? '' : probe.hasSudo ? 'sudo -n ' : '') : ''
  const ctx: FwCommandContext = {
    sudo,
    zone: state?.zone,
    nftTarget: state?.nftTarget,
  }

  const execute = useCallback(
    async (cmds: string[], okText: string, label: string) => {
      if (!sessionId || !cmds.length) return
      setOpLabel(label)
      try {
        for (const cmd of cmds) {
          const res = await window.api.sshExec(sessionId, cmd)
          if (res.code !== 0) {
            throw new Error((res.stderr || res.stdout).trim() || `exit ${res.code}`)
          }
        }
        message.success(okText)
        await reloadAll()
      } catch (e) {
        await errorAlert(t('system.opFailed'), e)
      } finally {
        setOpLabel(null)
      }
    },
    [sessionId, t, reloadAll],
  )

  const switchBackend = (b: FwBackend) => {
    if (!sessionId || b === backend) return
    void loadBackend(sessionId, b, sudo)
  }

  const addRule = async () => {
    if (!sessionId || !backend || !probe?.canWrite) return
    const p = normalizePort(port)
    if (!p.ok) {
      await errorAlert(t('system.fw.invalidPort'), t('system.fw.invalidPortHint'))
      return
    }
    const s = normalizeSource(source)
    if (!s.ok) {
      await errorAlert(t('system.fw.invalidPort'), t('system.fw.invalidSource'))
      return
    }
    if (!p.value && !s.value) {
      await errorAlert(t('system.fw.invalidPort'), t('system.fw.invalidPortHint'))
      return
    }
    const input: FwAddInput = {
      action,
      port: p.value,
      proto,
      source: s.value,
      comment: comment.trim(),
    }
    const cmds = buildAddCommands(backend, input, ctx)
    if (!cmds.length) return
    const ok = await confirm({
      title: t('system.fw.addTitle'),
      content: t('system.fw.addConfirm', {
        rule: describeRule(action, p.value, proto, s.value),
      }),
    })
    if (!ok) return
    await execute(cmds, t('system.fw.addDone'), t('system.fw.applying'))
    setPort('')
    setSource('')
    setComment('')
  }

  const deleteRule = async (rule: FwRule) => {
    if (!sessionId || !backend || !probe?.canWrite) return
    const ok = await confirm({
      title: t('system.fw.deleteTitle'),
      content: t('system.fw.deleteConfirm', { rule: rule.raw }),
      danger: true,
    })
    if (!ok) return
    await execute(
      buildDeleteCommands(backend, rule, ctx),
      t('system.fw.deleteDone'),
      t('system.fw.applying'),
    )
  }

  const toggleFirewall = async (enable: boolean) => {
    if (!sessionId || !backend || !probe?.canWrite) return
    const cmds = buildToggleCommands(backend, enable, ctx)
    if (!cmds.length) return
    const ok = await confirm({
      title: enable ? t('system.fw.enableTitle') : t('system.fw.disableTitle'),
      content: enable ? t('system.fw.enableConfirm') : t('system.fw.disableConfirm'),
      danger: !enable,
    })
    if (!ok) return
    await execute(
      cmds,
      enable ? t('system.fw.enableDone') : t('system.fw.disableDone'),
      t('system.fw.applying'),
    )
  }

  const changePolicy = async (value: string) => {
    if (!sessionId || !backend || !probe?.canWrite || value === state?.defaultPolicy) return
    const ok = await confirm({
      title: t('system.fw.defaultPolicy'),
      content: t('system.fw.policyConfirm'),
      danger: true,
    })
    if (!ok) return
    await execute(
      buildPolicyCommand(backend, value, ctx),
      t('system.fw.policyDone'),
      t('system.fw.applying'),
    )
  }

  const saveRules = async () => {
    if (!sessionId || !backend || !probe?.canWrite) return
    const cmds = buildPersistCommands(backend, ctx)
    if (!cmds.length) {
      message.warning(t('system.fw.saveRulesUnsupported'))
      return
    }
    const ok = await confirm({
      title: t('system.fw.saveRules'),
      content: t('system.fw.saveRulesConfirm'),
    })
    if (!ok) return
    setOpLabel(t('system.fw.applying'))
    try {
      let unsupported = false
      for (const cmd of cmds) {
        const res = await window.api.sshExec(sessionId, cmd)
        if (res.code !== 0) {
          throw new Error((res.stderr || res.stdout).trim() || `exit ${res.code}`)
        }
        if (res.stdout.includes(PERSIST_UNSUPPORTED_MARK)) unsupported = true
      }
      if (unsupported) message.warning(t('system.fw.saveRulesUnsupported'))
      else message.success(t('system.fw.saveRulesDone'))
    } catch (e) {
      await errorAlert(t('system.opFailed'), e)
    } finally {
      setOpLabel(null)
    }
  }

  const policyOptions = useMemo(() => {
    if (backend === 'ufw') {
      return [
        { value: 'allow', label: t('system.fw.policyAllow') },
        { value: 'deny', label: t('system.fw.policyDeny') },
        { value: 'reject', label: t('system.fw.policyReject') },
      ]
    }
    if (backend === 'firewalld') {
      return [
        { value: 'default', label: t('system.fw.policyDefault') },
        { value: 'ACCEPT', label: t('system.fw.policyAllow') },
        { value: 'DROP', label: t('system.fw.policyDeny') },
        { value: '%%REJECT%%', label: t('system.fw.policyReject') },
      ]
    }
    if (backend === 'iptables') {
      return [
        { value: 'ACCEPT', label: t('system.fw.policyAllow') },
        { value: 'DROP', label: t('system.fw.policyDeny') },
      ]
    }
    return []
  }, [backend, t])

  const rules = state?.rules ?? EMPTY_RULES
  const filteredRules = useMemo(() => {
    const kw = query.trim().toLowerCase()
    if (!kw) return rules
    return rules.filter(r =>
      [r.port, r.source, r.service, r.comment, r.raw]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
        .includes(kw),
    )
  }, [rules, query])

  if (!conn) return null

  const canToggle =
    !!probe?.canWrite &&
    !!backend &&
    (backend === 'ufw' ||
      ((backend === 'firewalld' || backend === 'nftables') && probe.hasSystemctl))

  return (
    <div className="flex flex-col h-full bg-bg">
      {/* 工具行 */}
      <div className="flex items-center gap-2 h-9 px-3 border-b border-bd shrink-0">
        <span className="text-xs text-dim font-mono inline-flex items-center min-w-0">
          <Shield size={13} className="mr-1.5 text-accent shrink-0" />
          <span className="text-accent truncate">
            {conn.username}@{conn.host}
          </span>
          {probe?.osName && <span className="text-faint shrink-0">&nbsp;· {probe.osName}</span>}
        </span>
        <div className="flex-1" />
        {probe && probe.available.length > 1 && (
          <div className="w-36">
            <Select
              value={backend ?? ''}
              onChange={v => switchBackend(v as FwBackend)}
              options={probe.available.map(b => ({ value: b, label: b }))}
            />
          </div>
        )}
        {probe && !probe.canWrite && (
          <Tooltip placement="bottom" label={t('system.fw.permHint')}>
            <span className="inline-flex items-center gap-1 text-[11px] text-warning">
              <AlertTriangle size={12} />
              {t('system.fw.readonly')}
            </span>
          </Tooltip>
        )}
        <Tooltip placement="bottom" label={t('common.refresh')}>
          <button
            onClick={() => void reloadAll()}
            disabled={!sessionId || loading}
            className="size-7 flex items-center justify-center rounded-md text-dim hover:text-fg hover:bg-hover transition-colors disabled:opacity-40"
          >
            <RefreshCw size={15} className={loading ? 'animate-spin' : ''} />
          </button>
        </Tooltip>
      </div>

      <div className="flex-1 min-h-0 relative">
        {!sessionId ? (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3">
            {status === 'connecting' ? (
              <>
                <Spinner size={22} />
                <div className="text-xs text-dim">
                  {t('term.connecting', { target: `${conn.host}:${conn.port}` })}
                </div>
              </>
            ) : (
              <>
                <div className="text-sm text-danger">{t('sftp.noSession')}</div>
                {connError && (
                  <div className="text-xs text-faint max-w-md text-center break-all selectable">
                    {connError}
                  </div>
                )}
                <button
                  onClick={() => void reconnect(tab.connectionId)}
                  className="text-xs text-accent hover:underline"
                >
                  {t('term.reconnect')}
                </button>
              </>
            )}
          </div>
        ) : loading && !state ? (
          <div className="h-full flex items-center justify-center gap-2 text-dim">
            <Spinner size={18} />
            <span className="text-xs">{t('common.loading')}</span>
          </div>
        ) : error ? (
          <div className="h-full flex flex-col items-center justify-center gap-2 px-6 text-center">
            <Shield size={28} strokeWidth={1.5} className="text-faint" />
            <div className="text-sm text-danger">{t('system.errRead')}</div>
            <div className="text-xs text-dim max-w-lg selectable break-all">{error}</div>
            <Button size="sm" className="mt-1" onClick={() => void reloadAll()}>
              {t('common.refresh')}
            </Button>
          </div>
        ) : !backend || !state ? (
          <Empty icon={<Shield size={30} strokeWidth={1.5} />} text={t('system.fw.unavailable')} />
        ) : (
          <div className="flex flex-col h-full">
            {/* 状态 / 策略 */}
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2 px-3 py-2 border-b border-bd shrink-0 text-[12px] text-dim">
              <span>
                {t('system.fw.backend')}:{' '}
                <span className="text-fg font-mono">{backend}</span>
              </span>
              <span className="flex items-center gap-2">
                <span>{t('system.fw.status')}</span>
                <span title={backend === 'iptables' ? t('system.fw.iptablesNoToggle') : undefined}>
                  <Switch
                    checked={state.active}
                    disabled={!canToggle}
                    onChange={v => void toggleFirewall(v)}
                  />
                </span>
                <span className={state.active ? 'text-accent' : 'text-dim'}>
                  {state.active ? t('system.fw.on') : t('system.fw.off')}
                </span>
              </span>
              {state.zone && (
                <span>
                  {t('system.fw.zone')}: <span className="text-fg font-mono">{state.zone}</span>
                </span>
              )}
              <span className="flex items-center gap-2">
                <span>{t('system.fw.defaultPolicy')}</span>
                {backend === 'nftables' ? (
                  <span className="text-fg font-mono" title={t('system.fw.nftPolicyReadonly')}>
                    {state.defaultPolicy || '-'}
                  </span>
                ) : (
                  <div className="w-36">
                    <Select
                      value={state.defaultPolicy ?? ''}
                      onChange={v => void changePolicy(v)}
                      options={policyOptions}
                      disabled={!probe?.canWrite}
                    />
                  </div>
                )}
              </span>
              {(backend === 'nftables' || backend === 'iptables') && (
                <Button
                  size="sm"
                  icon={<Save size={13} />}
                  disabled={!probe?.canWrite}
                  onClick={() => void saveRules()}
                >
                  {t('system.fw.saveRules')}
                </Button>
              )}
              {!state.structured && (
                <span className="text-[11px] text-faint">{t('system.fw.structuredFallback')}</span>
              )}
            </div>

            {probe && !probe.canWrite && (
              <div className="flex items-center gap-2 px-3 py-2 text-[11px] text-warning bg-warning/10 border-b border-bd shrink-0">
                <AlertTriangle size={13} />
                <span>
                  {t('system.fw.permDenied')} · {t('system.fw.permHint')}
                </span>
              </div>
            )}

            {/* 新增规则 */}
            <div className="flex flex-wrap items-center gap-2 px-3 py-2 border-b border-bd shrink-0">
              <div className="w-24">
                <Select
                  value={action}
                  onChange={v => setAction(v as 'allow' | 'deny')}
                  options={[
                    { value: 'allow', label: t('system.fw.actionAllow') },
                    { value: 'deny', label: t('system.fw.actionDeny') },
                  ]}
                  disabled={!probe?.canWrite}
                />
              </div>
              <div className="w-32">
                <Input
                  value={port}
                  onChange={e => setPort(e.target.value)}
                  placeholder={t('system.fw.portPh')}
                  title={t('system.fw.portHint')}
                  disabled={!probe?.canWrite}
                />
              </div>
              <div className="w-24">
                <Select
                  value={proto}
                  onChange={v => setProto(v as FwProto)}
                  options={[
                    { value: 'tcp', label: 'TCP' },
                    { value: 'udp', label: 'UDP' },
                    { value: 'any', label: t('system.fw.protoAny') },
                  ]}
                  disabled={!probe?.canWrite}
                />
              </div>
              <div className="w-40">
                <Input
                  value={source}
                  onChange={e => setSource(e.target.value)}
                  placeholder={t('system.fw.sourcePh')}
                  disabled={!probe?.canWrite}
                />
              </div>
              <div className="w-44">
                <Input
                  value={comment}
                  onChange={e => setComment(e.target.value)}
                  placeholder={t('system.fw.commentPh')}
                  disabled={!probe?.canWrite}
                />
              </div>
              <Button
                size="sm"
                variant="primary"
                disabled={!probe?.canWrite}
                onClick={() => void addRule()}
              >
                {t('system.fw.add')}
              </Button>
              <div className="flex-1" />
              <div className="w-48 relative">
                <Search size={13} className="absolute left-2 top-1/2 -translate-y-1/2 text-faint" />
                <Input
                  value={query}
                  onChange={e => setQuery(e.target.value)}
                  placeholder={t('system.fw.searchPh')}
                  className="pl-7"
                />
              </div>
            </div>

            {/* 规则表 */}
            <div className="flex-1 overflow-auto">
              <table className="w-full text-[12px] border-collapse">
                <thead className="sticky top-0 bg-bg z-10">
                  <tr className="text-dim border-b border-bd">
                    <th className="font-normal px-3 h-8 text-left w-20">{t('system.fw.action')}</th>
                    <th className="font-normal px-2 h-8 text-left w-40">{t('system.fw.port')}</th>
                    <th className="font-normal px-2 h-8 text-left w-20">{t('system.fw.proto')}</th>
                    <th className="font-normal px-2 h-8 text-left w-44">{t('system.fw.source')}</th>
                    <th className="font-normal px-2 h-8 text-left">{t('system.fw.comment')}</th>
                    <th className="font-normal px-2 h-8 text-right w-16">{t('system.actions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredRules.map(r => (
                    <tr key={r.id} className="border-b border-bd/40 hover:bg-hover">
                      <td className="px-3 h-8">
                        <span
                          className={`inline-flex items-center h-5 px-1.5 rounded text-[11px] ${
                            r.action === 'allow'
                              ? 'text-accent bg-accent-dim'
                              : r.action === 'deny'
                                ? 'text-danger bg-danger/10'
                                : 'text-dim bg-hover'
                          }`}
                        >
                          {r.action === 'allow'
                            ? t('system.fw.actionAllow')
                            : r.action === 'deny'
                              ? t('system.fw.actionDeny')
                              : '-'}
                        </span>
                      </td>
                      <td
                        className="px-2 h-8 font-mono text-fg truncate max-w-[220px]"
                        title={r.port || r.service || r.raw}
                      >
                        {r.kind === 'service'
                          ? `${t('system.fw.service')}: ${r.service ?? ''}`
                          : (r.port ?? '-')}
                      </td>
                      <td className="px-2 h-8 text-dim">
                        {r.proto === 'any'
                          ? t('system.fw.protoAny')
                          : (r.proto?.toUpperCase() ?? '-')}
                      </td>
                      <td
                        className="px-2 h-8 font-mono text-dim truncate max-w-[220px]"
                        title={r.source}
                      >
                        {r.source ?? '-'}
                      </td>
                      <td
                        className="px-2 h-8 text-dim truncate max-w-[360px]"
                        title={r.comment ?? r.raw}
                      >
                        {r.comment ?? (r.kind === 'rich' || r.kind === 'raw' ? r.raw : '-')}
                      </td>
                      <td className="px-2 h-8 text-right">
                        <Tooltip label={t('system.fw.delete')}>
                          <button
                            disabled={!probe?.canWrite}
                            onClick={() => void deleteRule(r)}
                            className="size-6 inline-flex items-center justify-center rounded text-dim hover:text-danger hover:bg-hover transition-colors disabled:opacity-25"
                          >
                            <Trash2 size={12} />
                          </button>
                        </Tooltip>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {filteredRules.length === 0 && (
                <div className="text-xs text-faint text-center py-6">{t('system.fw.emptyRules')}</div>
              )}
            </div>

            {/* 原始输出 */}
            <details className="border-t border-bd px-3 py-2 shrink-0 max-h-[32%] overflow-auto">
              <summary className="text-[11px] text-dim cursor-pointer select-none">
                {t('system.fw.raw')}
              </summary>
              <pre className="mt-2 text-[11px] leading-relaxed font-mono text-dim whitespace-pre-wrap break-all selectable">
                {state.raw || t('common.empty')}
              </pre>
            </details>
          </div>
        )}

        {opLabel && (
          <div className="absolute inset-0 bg-bg/50 flex flex-col items-center justify-center gap-2 z-20">
            <Spinner size={20} />
            <div className="text-xs text-dim">{opLabel}</div>
          </div>
        )}
      </div>
    </div>
  )
}