/* 防火墙解析、校验与命令生成（纯函数，供防火墙标签页使用） */
import { shq } from '../../utils/shell'

export type FwBackend = 'ufw' | 'firewalld' | 'nftables' | 'iptables'
export type FwAction = 'allow' | 'deny' | 'other'
export type FwProto = 'tcp' | 'udp' | 'any'
export type FwRuleKind = 'port' | 'service' | 'rich' | 'raw'

export interface NftTarget {
  family: string
  table: string
  chain: string
}

export interface FwRule {
  /** 后端内唯一删除标识：ufw 编号 / iptables 序号 / nft handle / firewalld 规则文本 */
  id: string
  action: FwAction
  kind: FwRuleKind
  port?: string
  proto?: FwProto
  source?: string
  service?: string
  comment?: string
  raw: string
}

export interface FwBackendState {
  backend: FwBackend
  active: boolean
  defaultPolicy?: string
  zone?: string
  rules: FwRule[]
  raw: string
  /** nft -j 不可用、只能展示原始文本时为 false */
  structured: boolean
  nftTarget?: NftTarget
}

export interface FwProbe {
  osName: string
  uid: number
  hasSudo: boolean
  canWrite: boolean
  hasSystemctl: boolean
  available: FwBackend[]
  active: Partial<Record<FwBackend, boolean>>
}

export interface FwAddInput {
  action: 'allow' | 'deny'
  /** 已规范化为单端口或 `起始-结束`，空串表示不限制端口 */
  port: string
  proto: FwProto
  source: string
  comment: string
}

export interface FwCommandContext {
  sudo: string
  zone?: string
  nftTarget?: NftTarget
}

export const FW_BACKEND_ORDER: FwBackend[] = ['ufw', 'firewalld', 'nftables', 'iptables']

/** iptables 保存时用于判断当前发行版是否支持自动持久化 */
export const PERSIST_UNSUPPORTED_MARK = '__MSH_UNSUPPORTED__'

interface NormalizeText {
  ok: boolean
  value: string
}

interface SourceResult extends NormalizeText {
  ipv6: boolean
}

const TOOL_TO_BACKEND: Record<string, FwBackend> = {
  ufw: 'ufw',
  'firewall-cmd': 'firewalld',
  nft: 'nftables',
  iptables: 'iptables',
}

function asRec(v: unknown): Record<string, unknown> | null {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null
}

function cleanLines(out: string): string[] {
  return out.replace(/\r/g, '').split('\n')
}

export function parseOsRelease(out: string): string {
  const pretty = out.match(/^PRETTY_NAME="?([^"\n]+)"?/m)
  if (pretty) return pretty[1].trim()
  const id = out.match(/^ID="?([^"\n]+)"?/m)
  const ver = out.match(/^VERSION_ID="?([^"\n]+)"?/m)
  if (!id) return ''
  return `${id[1]}${ver ? ` ${ver[1]}` : ''}`
}

export function parseToolList(out: string): FwBackend[] {
  const found = new Set<FwBackend>()
  for (const line of cleanLines(out)) {
    const b = TOOL_TO_BACKEND[line.trim()]
    if (b) found.add(b)
  }
  return FW_BACKEND_ORDER.filter(b => found.has(b))
}

export function pickDefaultBackend(probe: FwProbe): FwBackend | null {
  for (const b of FW_BACKEND_ORDER) if (probe.active[b]) return b
  for (const b of FW_BACKEND_ORDER) if (probe.available.includes(b)) return b
  return null
}

/** 端口输入：空串合法；单端口或 `起始-结束` / `起始:结束` */
export function normalizePort(raw: string): NormalizeText {
  const s = raw.trim()
  if (!s) return { ok: true, value: '' }
  const single = s.match(/^(\d{1,5})$/)
  if (single) {
    const n = Number(single[1])
    return n >= 1 && n <= 65535 ? { ok: true, value: String(n) } : { ok: false, value: '' }
  }
  const range = s.match(/^(\d{1,5})\s*[-:]\s*(\d{1,5})$/)
  if (range) {
    const a = Number(range[1])
    const b = Number(range[2])
    if (a >= 1 && b <= 65535 && a <= b) return { ok: true, value: `${a}-${b}` }
  }
  return { ok: false, value: '' }
}

/** 来源地址：空串合法；支持 IPv4/IPv6 与 CIDR */
export function normalizeSource(raw: string): SourceResult {
  const s = raw.trim()
  if (!s) return { ok: true, value: '', ipv6: false }
  const [addr, prefixStr] = s.split('/')
  if (addr.includes(':')) {
    if (!/^[0-9a-fA-F:.]+$/.test(addr)) return { ok: false, value: '', ipv6: true }
    if (prefixStr !== undefined) {
      const n = Number(prefixStr)
      if (!Number.isInteger(n) || n < 0 || n > 128) return { ok: false, value: '', ipv6: true }
    }
    return { ok: true, value: s, ipv6: true }
  }
  const parts = addr.split('.')
  if (parts.length !== 4 || parts.some(p => !/^\d{1,3}$/.test(p) || Number(p) > 255)) {
    return { ok: false, value: '', ipv6: false }
  }
  if (prefixStr !== undefined) {
    const n = Number(prefixStr)
    if (!Number.isInteger(n) || n < 0 || n > 32) return { ok: false, value: '', ipv6: false }
  }
  return { ok: true, value: s, ipv6: false }
}

export function parseUfwVerbose(out: string): { active: boolean; defaultPolicy?: string } {
  const active = /^Status:\s*active\b/m.test(out)
  const m = out.match(/^Default:\s*(\w+)\s+\(incoming\)/m)
  return { active, defaultPolicy: m?.[1] }
}

export function parseUfwNumbered(out: string): FwRule[] {
  const rules: FwRule[] = []
  for (const line of cleanLines(out)) {
    const m = line.match(
      /^\[\s*(\d+)\]\s+(.+?)\s+(ALLOW|DENY|REJECT|LIMIT)(?:\s+(IN|OUT|FWD))?\s+(.+)$/,
    )
    if (!m) continue
    const [, num, toRaw, act, , fromRaw] = m
    const to = toRaw.replace(/\s*\(v6\)\s*/, '').trim()
    let port: string | undefined
    let proto: FwProto | undefined
    if (to !== 'Anywhere' && to !== 'Anywhere(v6)') {
      const pm = to.match(/^(.+?)(?:\/(tcp|udp))?$/)
      if (pm) {
        port = pm[1]
        proto = (pm[2] as FwProto | undefined) ?? 'any'
      }
    }
    const source = fromRaw.replace(/\s*\(v6\)\s*$/, '').trim()
    rules.push({
      id: num,
      action:
        act === 'ALLOW' ? 'allow' : act === 'DENY' || act === 'REJECT' ? 'deny' : 'other',
      kind: 'port',
      port,
      proto,
      source: source && source !== 'Anywhere' ? source : undefined,
      raw: line.replace(/^\[\s*\d+\]\s+/, ''),
    })
  }
  return rules
}

export function parseFirewalldListAll(out: string): {
  zone?: string
  defaultPolicy?: string
  rules: FwRule[]
} {
  const lines = cleanLines(out)
  let zone: string | undefined
  let target: string | undefined
  const rules: FwRule[] = []
  const first = lines.find(l => l.trim())
  if (first) {
    const m = first.trim().match(/^(\S+)(?:\s+\(active\))?$/)
    if (m) zone = m[1]
  }
  for (const line of lines) {
    const t = line.trim()
    if (t.startsWith('target:')) {
      target = t.slice(7).trim() || undefined
      continue
    }
    if (t.startsWith('services:')) {
      for (const s of t.slice(9).trim().split(/\s+/).filter(Boolean)) {
        rules.push({
          id: `service:${s}`,
          action: 'allow',
          kind: 'service',
          service: s,
          proto: 'any',
          raw: `service ${s}`,
        })
      }
      continue
    }
    if (t.startsWith('ports:')) {
      for (const p of t.slice(6).trim().split(/\s+/).filter(Boolean)) {
        const [pp, pr] = p.split('/')
        rules.push({
          id: `port:${p}`,
          action: 'allow',
          kind: 'port',
          port: pp,
          proto: (pr as FwProto | undefined) ?? 'any',
          raw: `port ${p}`,
        })
      }
      continue
    }
    if (t.startsWith('rule ')) rules.push(parseFirewalldRichRule(t))
  }
  return { zone, defaultPolicy: target, rules }
}

export function parseFirewalldRichRule(raw: string): FwRule {
  const source = raw.match(/source address="([^"]+)"/)?.[1]
  const port = raw.match(/port port="([^"]+)"/)?.[1] ?? raw.match(/port="([^"]+)"/)?.[1]
  const proto = raw.match(/protocol="([^"]+)"/)?.[1]
  const service = raw.match(/service name="([^"]+)"/)?.[1]
  const comment =
    raw.match(/comment="([^"]*)"/)?.[1] ?? raw.match(/comment\s+"([^"]*)"/)?.[1]
  const actions = raw.match(/\b(accept|reject|drop)\b/g)
  const act = actions?.[actions.length - 1]
  return {
    id: `rich:${raw}`,
    action: act === 'accept' ? 'allow' : act ? 'deny' : 'other',
    kind: 'rich',
    port,
    proto: proto === 'tcp' || proto === 'udp' ? proto : undefined,
    source,
    service,
    comment,
    raw,
  }
}

export interface NftParseResult {
  rules: FwRule[]
  defaultPolicy?: string
  target?: NftTarget
  structured: boolean
}

function familyRank(family: string): number {
  if (family === 'inet') return 0
  if (family === 'ip') return 1
  if (family === 'ip6') return 2
  return 3
}

function nftValue(v: unknown): string | undefined {
  if (typeof v === 'number') return String(v)
  if (typeof v === 'string') return v
  const rec = asRec(v)
  if (!rec) return undefined
  if (Array.isArray(rec.range)) return `${rec.range[0]}-${rec.range[1]}`
  const prefix = asRec(rec.prefix)
  if (prefix) return `${prefix.addr}/${prefix.len}`
  if (Array.isArray(rec.set)) return rec.set.join(',')
  return undefined
}

interface NftRuleInfo {
  action: FwAction
  port?: string
  proto?: FwProto
  source?: string
}

function parseNftExpr(expr: unknown[]): NftRuleInfo {
  const info: NftRuleInfo = { action: 'other' }
  for (const e of expr) {
    const rec = asRec(e)
    if (!rec) continue
    if ('accept' in rec) info.action = 'allow'
    else if ('drop' in rec || 'reject' in rec) info.action = 'deny'
    const match = asRec(rec.match)
    if (!match) continue
    const left = asRec(match.left)
    const right = match.right
    const payload = asRec(left?.payload)
    if (payload) {
      const protocol = String(payload.protocol ?? '')
      const field = String(payload.field ?? '')
      if (field === 'dport') {
        info.port = nftValue(right)
        if (protocol === 'tcp' || protocol === 'udp') info.proto = protocol
      } else if (field === 'saddr') {
        info.source = nftValue(right)
      }
    }
    const meta = asRec(left?.meta)
    if (meta && meta.key === 'l4proto') {
      const v = String(right ?? '')
      if (v === 'tcp' || v === 'udp') info.proto = v
    }
  }
  return info
}

function buildNftRaw(
  target: NftTarget,
  handle: string,
  info: NftRuleInfo,
  comment?: string,
): string {
  const parts = [target.family, target.table, target.chain, `#${handle}`]
  if (info.source) parts.push(`saddr ${info.source}`)
  if (info.port) parts.push(info.proto ? `${info.proto} dport ${info.port}` : `dport ${info.port}`)
  parts.push(info.action === 'allow' ? 'accept' : info.action === 'deny' ? 'drop' : 'other')
  if (comment) parts.push(`comment "${comment}"`)
  return parts.join(' ')
}

export function parseNftJson(raw: string): NftParseResult {
  let data: unknown
  try {
    data = JSON.parse(raw)
  } catch {
    return { rules: [], structured: false }
  }
  const items = (data as { nftables?: unknown[] })?.nftables
  if (!Array.isArray(items)) return { rules: [], structured: false }

  const chains: { family: string; table: string; chain: string; policy?: string }[] = []
  for (const item of items) {
    const chain = asRec(asRec(item)?.chain)
    if (!chain || chain.hook !== 'input') continue
    chains.push({
      family: String(chain.family ?? ''),
      table: String(chain.table ?? ''),
      chain: String(chain.name ?? ''),
      policy: chain.policy ? String(chain.policy) : undefined,
    })
  }
  if (!chains.length) return { rules: [], structured: true }

  chains.sort((a, b) => familyRank(a.family) - familyRank(b.family))
  const target = chains[0]
  const rules: FwRule[] = []
  for (const item of items) {
    const rule = asRec(asRec(item)?.rule)
    if (!rule) continue
    if (
      String(rule.family) !== target.family ||
      String(rule.table) !== target.table ||
      String(rule.chain) !== target.chain
    ) {
      continue
    }
    const handle = String(rule.handle ?? '')
    const expr = Array.isArray(rule.expr) ? rule.expr : []
    const info = parseNftExpr(expr)
    const comment = rule.comment ? String(rule.comment) : undefined
    rules.push({
      id: `${target.family}/${target.table}/${target.chain}#${handle}`,
      action: info.action,
      kind: 'port',
      port: info.port,
      proto: info.proto,
      source: info.source,
      comment,
      raw: buildNftRaw(target, handle, info, comment),
    })
  }
  return {
    rules,
    defaultPolicy: target.policy,
    target: { family: target.family, table: target.table, chain: target.chain },
    structured: true,
  }
}

export function parseNftText(raw: string): NftParseResult {
  const m = raw.match(/hook\s+input\b[\s\S]{0,300}?policy\s+(\w+)/)
  return { rules: [], defaultPolicy: m?.[1], structured: false }
}

export function parseIptablesS(out: string): { policy?: string; rules: FwRule[] } {
  const rules: FwRule[] = []
  let policy: string | undefined
  let index = 0
  for (const line of cleanLines(out)) {
    const s = line.trim()
    if (s.startsWith('-P INPUT ')) {
      policy = s.replace(/^-P INPUT\s*/, '')
      continue
    }
    if (!s.startsWith('-A INPUT ')) continue
    index += 1
    const proto = s.match(/\s-p\s+(\w+)/)?.[1]
    const port = s.match(/--dport\s+(\S+)/)?.[1]
    const rawSource = s.match(/\s-s\s+(\S+)/)?.[1]
    const target = s.match(/-j\s+(\S+)/)?.[1]
    const comment = s.match(/--comment\s+(?:"([^"]*)"|(\S+))/)
    rules.push({
      id: String(index),
      action:
        target === 'ACCEPT' ? 'allow' : target === 'DROP' || target === 'REJECT' ? 'deny' : 'other',
      kind: 'port',
      port,
      proto: proto === 'tcp' || proto === 'udp' ? proto : undefined,
      source: rawSource?.endsWith('/32') ? rawSource.slice(0, -3) : rawSource,
      comment: comment ? (comment[1] ?? comment[2]) : undefined,
      raw: s.replace(/^-A INPUT\s+/, ''),
    })
  }
  return { policy, rules }
}

function protos(proto: FwProto): ('tcp' | 'udp')[] {
  return proto === 'any' ? ['tcp', 'udp'] : [proto]
}

export function buildAddCommands(
  backend: FwBackend,
  input: FwAddInput,
  ctx: FwCommandContext,
): string[] {
  const { action, port, proto, source, comment } = input
  if (!port && !source) return []
  const s = ctx.sudo

  if (backend === 'ufw') {
    const base = `${s}ufw ${action === 'allow' ? 'allow' : 'deny'}`
    const from = source ? ` from ${source}` : ''
    const cmt = comment ? ` comment ${shq(comment)}` : ''
    if (!port) return [`${base}${from}${cmt}`]
    return protos(proto).map(
      p => `${base}${from} to any port ${port.replace(/-/g, ':')} proto ${p}${cmt}`,
    )
  }

  if (backend === 'firewalld') {
    const zone = ctx.zone || 'public'
    const reload = `${s}firewall-cmd --reload`
    if (action === 'allow' && !source && !comment && port) {
      return [
        ...protos(proto).map(
          p => `${s}firewall-cmd --permanent --zone=${zone} --add-port=${port}/${p}`,
        ),
        reload,
      ]
    }
    const family = source.includes(':') ? 'ipv6' : 'ipv4'
    const head = [`rule family="${family}"`]
    if (source) head.push(`source address="${source}"`)
    const verdict = action === 'allow' ? 'accept' : 'drop'
    const build = (p?: 'tcp' | 'udp') => {
      const parts = [...head]
      if (port && p) parts.push(`port port="${port}" protocol="${p}"`)
      parts.push(verdict)
      if (comment) parts.push(`comment "${comment.replace(/"/g, "'")}"`)
      return `${s}firewall-cmd --permanent --zone=${zone} --add-rich-rule=${shq(parts.join(' '))}`
    }
    return [...(port ? protos(proto).map(p => build(p)) : [build()]), reload]
  }

  if (backend === 'nftables') {
    const target = ctx.nftTarget ?? { family: 'inet', table: 'filter', chain: 'input' }
    const { family, table, chain } = target
    const ensure = [
      `${s}nft list table ${family} ${table} >/dev/null 2>&1 || ${s}nft add table ${family} ${table}`,
      `${s}nft list chain ${family} ${table} ${chain} >/dev/null 2>&1 || ${s}nft ${shq(
        `add chain ${family} ${table} ${chain} { type filter hook input priority 0; policy accept; }`,
      )}`,
    ]
    const addrPrefix =
      family === 'ip6' || (family === 'inet' && source.includes(':')) ? 'ip6' : 'ip'
    const verdict = action === 'allow' ? 'accept' : 'drop'
    const cmt = comment ? ` comment "${comment.replace(/"/g, '\\"')}"` : ''
    const build = (p?: 'tcp' | 'udp') => {
      const parts = [`add rule ${family} ${table} ${chain}`]
      if (source) parts.push(`${addrPrefix} saddr ${source}`)
      if (port && p) parts.push(`${p} dport ${port}`)
      parts.push(`${verdict}${cmt}`)
      return `${s}nft ${shq(parts.join(' '))}`
    }
    return [...ensure, ...(port ? protos(proto).map(p => build(p)) : [build()])]
  }

  const verdict = action === 'allow' ? 'ACCEPT' : 'DROP'
  const build = (p?: 'tcp' | 'udp') => {
    const parts = [`${s}iptables -I INPUT`]
    if (source) parts.push(`-s ${source}`)
    if (port && p) parts.push(`-p ${p} -m ${p} --dport ${port.replace(/-/g, ':')}`)
    if (comment) parts.push(`-m comment --comment ${shq(comment)}`)
    parts.push(`-j ${verdict}`)
    return parts.join(' ')
  }
  return port ? protos(proto).map(p => build(p)) : [build()]
}

export function buildDeleteCommands(
  backend: FwBackend,
  rule: FwRule,
  ctx: FwCommandContext,
): string[] {
  const s = ctx.sudo
  if (backend === 'ufw') return [`${s}ufw --force delete ${rule.id}`]

  if (backend === 'firewalld') {
    const zone = ctx.zone || 'public'
    const reload = `${s}firewall-cmd --reload`
    if (rule.kind === 'port' && rule.port) {
      const p = rule.proto === 'udp' ? 'udp' : 'tcp'
      return [
        `${s}firewall-cmd --permanent --zone=${zone} --remove-port=${rule.port}/${p}`,
        reload,
      ]
    }
    if (rule.kind === 'service' && rule.service) {
      return [`${s}firewall-cmd --permanent --zone=${zone} --remove-service=${rule.service}`, reload]
    }
    return [
      `${s}firewall-cmd --permanent --zone=${zone} --remove-rich-rule=${shq(rule.raw)}`,
      reload,
    ]
  }

  if (backend === 'nftables') {
    const m = rule.id.match(/^([^/]+)\/([^/]+)\/([^#]+)#(\d+)$/)
    if (!m) return []
    return [`${s}nft delete rule ${m[1]} ${m[2]} ${m[3]} handle ${m[4]}`]
  }

  return [`${s}iptables -D INPUT ${rule.id}`]
}

export function buildToggleCommands(
  backend: FwBackend,
  enable: boolean,
  ctx: FwCommandContext,
): string[] {
  const s = ctx.sudo
  if (backend === 'ufw') return [`${s}ufw --force ${enable ? 'enable' : 'disable'}`]
  if (backend === 'firewalld') {
    return [`${s}systemctl ${enable ? 'enable --now' : 'disable --now'} firewalld`]
  }
  if (backend === 'nftables') {
    return [`${s}systemctl ${enable ? 'enable --now' : 'disable --now'} nftables`]
  }
  return []
}

export function buildPolicyCommand(
  backend: FwBackend,
  policy: string,
  ctx: FwCommandContext,
): string[] {
  const s = ctx.sudo
  if (backend === 'ufw') return [`${s}ufw default ${policy} incoming`]
  if (backend === 'firewalld') {
    const zone = ctx.zone || 'public'
    return [
      `${s}firewall-cmd --permanent --zone=${zone} --set-target=${policy}`,
      `${s}firewall-cmd --reload`,
    ]
  }
  if (backend === 'iptables') return [`${s}iptables -P INPUT ${policy}`]
  return []
}

export function buildPersistCommands(backend: FwBackend, ctx: FwCommandContext): string[] {
  const s = ctx.sudo
  if (backend === 'nftables') {
    return [`${s}sh -c ${shq('nft list ruleset > /etc/nftables.conf')}`]
  }
  if (backend === 'iptables') {
    const script =
      'if [ -d /etc/iptables ]; then iptables-save > /etc/iptables/rules.v4; ' +
      'elif [ -d /etc/sysconfig ]; then iptables-save > /etc/sysconfig/iptables; ' +
      `else echo ${PERSIST_UNSUPPORTED_MARK}; fi`
    return [`${s}sh -c ${shq(script)}`]
  }
  return []
}