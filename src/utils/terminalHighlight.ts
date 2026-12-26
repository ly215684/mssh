/**
 * 终端输出关键词高亮：在 SSH 原始字节流写入 xterm 之前，对可见文本中的
 * 常见命令关键词与当前主机名注入 SGR 真彩色。转义序列原样透传，
 * 逐块流式处理，未完成的尾部 token / 转义序列短暂保留后冲刷。
 */

/** 默认高亮的常见命令关键词（整词匹配，忽略大小写） */
export const DEFAULT_HIGHLIGHT_KEYWORDS: string[] = [
  'ls', 'll', 'la', 'cd', 'pwd', 'cat', 'cp', 'mv', 'rm', 'mkdir', 'rmdir',
  'touch', 'chmod', 'chown', 'chgrp', 'ln', 'find', 'grep', 'egrep', 'sed',
  'awk', 'sort', 'uniq', 'wc', 'cut', 'tr', 'xargs', 'tee', 'diff', 'tar',
  'gzip', 'gunzip', 'zip', 'unzip', 'curl', 'wget', 'ssh', 'scp', 'rsync',
  'git', 'svn', 'docker', 'docker-compose', 'podman', 'kubectl', 'helm',
  'systemctl', 'service', 'journalctl', 'ps', 'top', 'htop', 'kill', 'killall',
  'pkill', 'netstat', 'ss', 'ip', 'ifconfig', 'ping', 'traceroute', 'nslookup',
  'dig', 'nmap', 'iptables', 'firewall-cmd', 'ufw', 'apt', 'apt-get', 'yum',
  'dnf', 'pacman', 'npm', 'pnpm', 'yarn', 'node', 'deno', 'bun', 'python',
  'python3', 'pip', 'pip3', 'go', 'cargo', 'make', 'cmake', 'gcc', 'g++',
  'vim', 'vi', 'nano', 'emacs', 'echo', 'printf', 'sudo', 'su', 'export',
  'source', 'env', 'tail', 'head', 'more', 'less', 'df', 'du', 'free', 'mount',
  'uname', 'hostname', 'whoami', 'id', 'date', 'uptime', 'crontab', 'nginx',
  'mysql', 'psql', 'redis-cli', 'mongod', 'ln', 'reboot', 'shutdown', 'clear',
]

/** 供着色器实时读取的解析后配置 */
export interface ResolvedHighlight {
  enabled: boolean
  /** 当前连接主机名（命中时固定使用 accent 色） */
  host: string
  /** 当前 UI 主题强调色 */
  accent: string
  /** 关键词集合（小写） */
  keywords: Set<string>
  /** 随机配色池（#RRGGBB） */
  palette: string[]
}

type WriteFn = (data: string) => void

/** 尾部未完成 token 的保留时长（毫秒） */
const FLUSH_DELAY = 30
const RESET_FG = '\x1b[39m'

/** 词字符：字母/数字/下划线/连字符/点/@（点用于含域名的 host，@ 让 user@host 成为整体） */
function isWordChar(ch: string): boolean {
  const c = ch.charCodeAt(0)
  return (
    (c >= 0x30 && c <= 0x39) || // 0-9
    (c >= 0x41 && c <= 0x5a) || // A-Z
    (c >= 0x61 && c <= 0x7a) || // a-z
    c === 0x5f || // _
    c === 0x2d || // -
    c === 0x2e || // .
    c === 0x40 // @
  )
}

function hexToRgb(hex: string): [number, number, number] | null {
  const m = /^#?([0-9a-fA-F]{6})$/.exec(hex.trim())
  if (!m) return null
  const n = parseInt(m[1], 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

/** 生成 SGR 真彩色前景序列（非法颜色返回空串） */
function sgrFg(hex: string): string {
  const rgb = hexToRgb(hex)
  if (!rgb) return ''
  return `\x1b[38;2;${rgb[0]};${rgb[1]};${rgb[2]}m`
}

function pickRandom(palette: string[]): string | null {
  if (!palette || palette.length === 0) return null
  return palette[(Math.random() * palette.length) | 0] ?? null
}

interface EscParse {
  end: number
  sgr: boolean
  params: string
}

/**
 * 从 i 处解析一个完整转义序列；序列不完整时返回 null（需要更多数据）。
 */
function parseEscape(s: string, i: number): EscParse | null {
  if (i + 1 >= s.length) return null
  const next = s[i + 1]

  if (next === '[') {
    let j = i + 2
    while (j < s.length) {
      const c = s.charCodeAt(j)
      if (c >= 0x40 && c <= 0x7e) {
        return { end: j + 1, sgr: c === 0x6d /* m */, params: s.slice(i + 2, j) }
      }
      j++
    }
    return null
  }

  if (next === ']') {
    // OSC：以 BEL 或 ESC \ 结束
    let j = i + 2
    while (j < s.length) {
      const c = s.charCodeAt(j)
      if (c === 0x07) return { end: j + 1, sgr: false, params: '' }
      if (c === 0x1b && s[j + 1] === '\\') return { end: j + 2, sgr: false, params: '' }
      j++
    }
    return null
  }

  if (next === 'P' || next === 'X' || next === '^' || next === '_') {
    // DCS / SOS / PM / APC：以 ST 结束
    let j = i + 2
    while (j < s.length) {
      const c = s.charCodeAt(j)
      if (c === 0x1b && s[j + 1] === '\\') return { end: j + 2, sgr: false, params: '' }
      if (c === 0x07) return { end: j + 1, sgr: false, params: '' }
      j++
    }
    return null
  }

  // 两字节转义（如 ESC M / ESC 7）
  return { end: i + 2, sgr: false, params: '' }
}

/** 依据 SGR 参数更新「前景是否非默认」状态 */
function applySgr(colored: boolean, params: string): boolean {
  if (params === '') return false // ESC[m 等价于重置
  const codes = params.split(';')
  let state = colored
  let i = 0
  while (i < codes.length) {
    const raw = codes[i].trim()
    if (raw === '') {
      state = false
      i++
      continue
    }
    const n = parseInt(raw, 10)
    if (Number.isNaN(n)) {
      i++
      continue
    }
    if (n === 0 || n === 39) {
      state = false
      i++
      continue
    }
    if ((n >= 30 && n <= 37) || (n >= 90 && n <= 97)) {
      state = true
      i++
      continue
    }
    if (n === 38 || n === 48) {
      if (n === 38) state = true
      const mode = codes[i + 1]
      if (mode === '5') i += 3
      else if (mode === '2') i += 5
      else i += 1
      continue
    }
    i++
  }
  return state
}

/** 流式着色器：把 SSH 数据经处理后再写入终端 */
export class TerminalHighlighter {
  private pending = ''
  private fgColored = false
  private timer: ReturnType<typeof setTimeout> | null = null

  constructor(
    private readonly write: WriteFn,
    private readonly getConfig: () => ResolvedHighlight,
  ) {}

  /** 输入一块 SSH 数据 */
  push(chunk: string): void {
    const cfg = this.getConfig()
    if (!cfg.enabled) {
      // 旁路：清空缓冲并原样写入，零额外开销
      this.clearTimer()
      if (this.pending) {
        const rest = this.pending
        this.pending = ''
        this.write(rest)
      }
      this.fgColored = false
      this.write(chunk)
      return
    }

    this.pending += chunk
    const out = this.process(false, cfg)
    if (out) this.write(out)

    if (this.pending) this.scheduleFlush()
    else this.clearTimer()
  }

  /** 冲刷剩余内容并停止（终端销毁前调用） */
  dispose(): void {
    this.clearTimer()
    if (!this.pending) return
    const out = this.process(true, this.getConfig())
    this.pending = ''
    if (out) this.write(out)
  }

  private scheduleFlush(): void {
    this.clearTimer()
    this.timer = setTimeout(() => {
      this.timer = null
      if (!this.pending) return
      const out = this.process(true, this.getConfig())
      if (out) this.write(out)
    }, FLUSH_DELAY)
  }

  private clearTimer(): void {
    if (this.timer) {
      clearTimeout(this.timer)
      this.timer = null
    }
  }

  /** 处理缓冲：final=true 时不再保留尾部 token */
  private process(final: boolean, cfg: ResolvedHighlight): string {
    const s = this.pending
    let out = ''
    let fg = this.fgColored
    let token = ''
    let i = 0
    let rest = ''
    let ended = false

    while (i < s.length) {
      const ch = s[i]

      if (ch === '\x1b') {
        const esc = parseEscape(s, i)
        if (!esc) {
          // 不完整的转义序列
          out += this.flushToken(token, fg, cfg)
          token = ''
          if (final) {
            out += s.slice(i)
          } else {
            rest = s.slice(i)
            ended = true
          }
          i = s.length
          break
        }
        out += this.flushToken(token, fg, cfg)
        token = ''
        out += s.slice(i, esc.end)
        if (esc.sgr) fg = applySgr(fg, esc.params)
        i = esc.end
        continue
      }

      if (isWordChar(ch)) {
        token += ch
        i++
        continue
      }

      // 非词边界：先冲刷 token，再原样输出该字符
      out += this.flushToken(token, fg, cfg)
      token = ''
      out += ch
      i++
    }

    if (!ended) {
      if (final) {
        out += this.flushToken(token, fg, cfg)
        token = ''
        rest = ''
      } else {
        // 保留尾部 token，等待下一块或定时器
        rest = token
        token = ''
      }
    }

    this.pending = rest
    this.fgColored = fg
    return out
  }

  /** 输出一个完整 token（命中主机名/关键词时注入颜色） */
  private flushToken(token: string, fg: boolean, cfg: ResolvedHighlight): string {
    if (!token) return ''
    // 程序已自行着色时保持原样，避免破坏其配色
    if (fg) return token

    const lower = token.toLowerCase()
    const at = token.indexOf('@')
    // 主机名：精确匹配连接地址，或形如 user@host 的整体（提示符里的 root@主机名 一并高亮）
    const isHost =
      (!!cfg.host && lower === cfg.host.toLowerCase()) || (at > 0 && at < token.length - 1)
    if (isHost) {
      const seq = sgrFg(cfg.accent)
      if (seq) return seq + token + RESET_FG
    }
    if (cfg.keywords.has(lower)) {
      const color = pickRandom(cfg.palette)
      const seq = color ? sgrFg(color) : ''
      if (seq) return seq + token + RESET_FG
    }
    return token
  }
}