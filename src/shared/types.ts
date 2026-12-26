/* ============================================================
   mssh 主/渲染进程共享类型定义
   ============================================================ */

/** 认证方式 */
export type AuthType = 'password' | 'key'

/** 连接协议 */
export type ConnProtocol = 'ssh' | 'telnet' | 'vnc'

/** 服务器连接配置 */
export interface Connection {
  id: string
  name: string
  /** 连接协议（缺省为 ssh，旧配置无此字段） */
  protocol?: ConnProtocol
  host: string
  port: number
  /** SSH 必填；Telnet 可选（填写后自动应答 login/password 提示） */
  username: string
  authType: AuthType
  /** 密码（由 configStore 加密存储，渲染进程拿到的是明文或空） */
  password?: string
  /** 私钥内容（OpenSSH/PEM 文本，由 configStore 加密存储，渲染进程拿到的是明文或空） */
  privateKey?: string
  /** 旧版配置遗留的私钥文件路径（仅为兼容已保存的连接，新配置不再写入） */
  privateKeyPath?: string
  /** 私钥口令 */
  keyPassphrase?: string
  /** 启用 X11 转发（在远程运行图形界面程序，需本地 X 服务器） */
  x11Forwarding?: boolean
  /** 所属分组 id */
  groupId?: string | null
  createdAt: number
  lastUsedAt?: number
}

/** 连接分组 */
export interface ConnGroup {
  id: string
  name: string
  collapsed?: boolean
}

/** 终端关键词高亮设置 */
export interface TerminalHighlightSettings {
  /** 是否启用关键词高亮 */
  enabled: boolean
  /** 关键词随机取色的颜色池（#RRGGBB） */
  palette: string[]
  /** 用户自定义的额外高亮关键词（在内置常见命令之外追加，整词匹配） */
  keywords: string[]
}

/** 默认关键词高亮配色池（深浅主题下均保持可读） */
export const DEFAULT_HIGHLIGHT_PALETTE = [
  '#f87171',
  '#fbbf24',
  '#34d399',
  '#38bdf8',
  '#c084fc',
  '#f472b6',
  '#facc15',
  '#2dd4bf',
]

/** 终端设置 */
export interface TerminalSettings {
  fontFamily: string
  fontSize: number
  cursorStyle: 'block' | 'underline' | 'bar'
  cursorBlink: boolean
  scrollback: number
  bellStyle: 'none' | 'sound'
  /** 远程文本编辑器允许的最大文件大小（MB） */
  editorMaxSizeMB: number
  /** 输出关键词高亮 */
  highlight: TerminalHighlightSettings
}

/** SSH 连接设置 */
export interface SshSettings {
  /** keepalive 间隔（秒），0 = 关闭 */
  keepaliveInterval: number
  /** 连接超时（秒） */
  connectTimeout: number
  /** 启用压缩 */
  compression: boolean
  /** 意外断开后自动重连 */
  autoReconnect: boolean
  /** SFTP 传输并发请求数（1-64）。服务器 sftp 实现兼容性差时应调低 */
  transferConcurrency: number
  /** SFTP 传输限速（KB/s，0 = 不限速） */
  transferSpeedLimitKBps: number
  /** 本地 X 服务器的 DISPLAY 地址（主机:显示号，如 127.0.0.1:0；留空按 :0 处理） */
  x11Display: string
}

export type Language = 'zh-CN' | 'en-US'

/** 亮色主题（同一套令牌结构，仅配色不同，见 styles/tokens.css） */
export type LightThemeId = 'celadon' | 'mist' | 'violet' | 'paper' | 'moonstone'

/** 暗色主题 */
export type DarkThemeId = 'dark' | 'deepsea' | 'plum' | 'onyx'

/** 主题：暗色 + 亮色变体 */
export type ThemeMode = DarkThemeId | LightThemeId

/** AI 服务商预设（均提供 OpenAI Chat Completions 兼容接口） */
export type AiProviderId =
  | 'openai'
  | 'deepseek'
  | 'moonshot'
  | 'dashscope'
  | 'bigmodel'
  | 'volcengine'
  | 'siliconflow'
  | 'custom'

/** AI 助手交互模式：chat=仅对话；agent=可通过 MCP 工具操作当前服务器 */
export type AiMode = 'chat' | 'agent'

/** 代理模式工具审批策略：manual=逐次确认；auto=自动执行 */
export type AiApprovalMode = 'manual' | 'auto'

/** AI 大模型设置（apiKey 由 configStore 加密落盘） */
export interface AiSettings {
  provider: AiProviderId
  /** API Key（渲染进程拿到的是明文，configStore 落盘时加密） */
  apiKey: string
  /** OpenAI 兼容接口根地址（以 /v1 等结尾，不含 /chat/completions） */
  baseUrl: string
  /** 模型名称（火山方舟等填接入点 ID，如 ep-xxx） */
  model: string
  /** 系统提示词 */
  systemPrompt: string
  /** 交互模式（默认对话模式） */
  mode: AiMode
  /** 代理模式审批策略（默认手动审批） */
  approvalMode: AiApprovalMode
}

/** 模型返回的工具调用（OpenAI 兼容结构，作为历史消息回传） */
export interface ChatToolCall {
  id: string
  type: 'function'
  function: { name: string; arguments: string }
}

/** 对话消息（主/渲染共享，发送给兼容接口的标准结构） */
export interface ChatMessage {
  role: 'system' | 'user' | 'assistant' | 'tool'
  /** assistant 仅调用工具或 tool 结果异常时可能为 null */
  content: string | null
  /** assistant 消息中请求调用的工具（代理模式历史） */
  tool_calls?: ChatToolCall[]
  /** tool 消息对应的调用 id */
  tool_call_id?: string
}

/** 代理模式执行上下文：绑定当前终端所在的 SSH 会话 */
export interface AiAgentContext {
  sessionId: string
  host: string
  username: string
  /** 连接名称（展示用） */
  connectionName?: string
}

/** 发起一次 AI 请求的载荷 */
export interface AiStartPayload {
  messages: ChatMessage[]
  mode: AiMode
  /** 代理模式必填：当前终端会话 */
  context?: AiAgentContext
}

/** MCP 工具调用状态（渲染端工具卡片展示） */
export type AiToolStatus = 'pending' | 'running' | 'done' | 'error' | 'denied'

/** 一次 MCP 工具调用（主进程 → 渲染端事件，并按 id 合并到消息） */
export interface AiToolCall {
  /** 模型返回的调用 id（tool_call_id） */
  id: string
  /** MCP 工具名，如 run_command */
  name: string
  /** 解析后的参数 */
  args: Record<string, unknown>
  /** 执行前是否必须由用户确认 */
  needsApproval: boolean
  status: AiToolStatus
  /** 执行输出（已截断，用于工具卡片展示） */
  output?: string
}

/** AI 连通性测试失败类别（渲染端据此给出本地化排查提示） */
export type AiErrorCode = 'timeout' | 'proxy' | 'dns' | 'network' | 'http' | 'parse'

/** AI 连通性测试结果（设置页测试按钮） */
export interface AiTestResult {
  ok: boolean
  /** 成功时模型的简短回复 */
  reply?: string
  /** 失败时的可读错误信息 */
  error?: string
  /** 失败类别 */
  code?: AiErrorCode
}

/** 服务商预设（主/渲染共享的静态数据） */
export interface AiProviderPreset {
  id: AiProviderId
  baseUrl: string
  model: string
}

export const AI_PROVIDER_PRESETS: AiProviderPreset[] = [
  { id: 'deepseek', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat' },
  { id: 'openai', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o-mini' },
  { id: 'moonshot', baseUrl: 'https://api.moonshot.cn/v1', model: 'moonshot-v1-8k' },
  {
    id: 'dashscope',
    baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    model: 'qwen-plus',
  },
  { id: 'bigmodel', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-4-flash' },
  { id: 'volcengine', baseUrl: 'https://ark.cn-beijing.volces.com/api/v3', model: '' },
  { id: 'siliconflow', baseUrl: 'https://api.siliconflow.cn/v1', model: 'deepseek-ai/DeepSeek-V3' },
  { id: 'custom', baseUrl: '', model: '' },
]

/** WebDAV 云同步配置 */
export interface WebDavSettings {
  /** WebDAV 服务器根地址，如 https://dav.jianguoyun.com/dav/ */
  url: string
  username: string
  /** 密码（由 configStore 加密存储） */
  password: string
  /** 远程目录，如 mssh-sync（不存在时上传会自动创建） */
  remoteDir: string
  /** 备份文件名，如 mssh-sync.mssh */
  fileName: string
}

/** 配置同步设置 */
export interface SyncSettings {
  /** 同步口令：跨设备加解密备份，由 configStore 加密存储 */
  password: string
  webdav: WebDavSettings
}

/** 终端工具栏可配置按钮 */
export type ToolbarItemId =
  | 'ai'
  | 'docker'
  | 'cron'
  | 'monitor'
  | 'firewall'
  | 'system'
  | 'sftp'

/** 终端工具栏按钮状态 */
export interface ToolbarItemState {
  id: ToolbarItemId
  enabled: boolean
}

/** 终端工具栏设置（items 顺序即渲染顺序） */
export interface ToolbarSettings {
  items: ToolbarItemState[]
}

export const DEFAULT_TOOLBAR_ITEMS: ToolbarItemState[] = [
  { id: 'ai', enabled: true },
  { id: 'docker', enabled: true },
  { id: 'cron', enabled: true },
  { id: 'monitor', enabled: true },
  { id: 'firewall', enabled: true },
  { id: 'system', enabled: true },
  { id: 'sftp', enabled: true },
]

/** 归一化工具栏配置：过滤未知/重复 id，补齐缺失项（默认启用） */
export function normalizeToolbarSettings(
  toolbar?: Partial<ToolbarSettings> | null,
): ToolbarSettings {
  const known = new Set<ToolbarItemId>(DEFAULT_TOOLBAR_ITEMS.map(i => i.id))
  const seen = new Set<ToolbarItemId>()
  const items: ToolbarItemState[] = []
  for (const it of toolbar?.items ?? []) {
    const id = it?.id as ToolbarItemId
    if (!known.has(id) || seen.has(id)) continue
    seen.add(id)
    items.push({ id, enabled: it.enabled !== false })
  }
  for (const def of DEFAULT_TOOLBAR_ITEMS) {
    if (!seen.has(def.id)) items.push({ ...def })
  }
  return { items }
}

/** 应用设置 */
export interface AppSettings {
  language: Language
  theme: ThemeMode
  /** 启动时恢复上次会话 */
  restoreSession: boolean
  /** 自动检查更新 */
  autoUpdate: boolean
  terminal: TerminalSettings
  toolbar: ToolbarSettings
  ssh: SshSettings
  ai: AiSettings
  sync: SyncSettings
}

/** 同步范围：all = 全部配置，connections = 仅连接列表（连接 + 分组） */
export type SyncScope = 'all' | 'connections'

/** 同步载荷（加密前的内容，敏感字段为明文） */
export interface SyncData {
  /** 同步范围，旧备份无此字段时视为全部配置 */
  scope?: SyncScope
  /** 仅同步连接列表时不含设置 */
  settings?: AppSettings
  connections: Connection[]
  groups: ConnGroup[]
  layout?: LayoutState | null
}

/** 同步信封（写入文件 / 上传 WebDAV 的加密结构） */
export interface SyncEnvelope {
  format: 'mssh-sync'
  version: 1
  alg: 'aes-256-gcm'
  kdf: 'pbkdf2-sha256'
  iterations: number
  salt: string
  iv: string
  tag: string
  data: string
  createdAt: number
}

/** 导出到文件的结果 */
export interface SyncFileResult {
  canceled: boolean
  path?: string
  connections: number
  groups: number
}

/** WebDAV 上传结果 */
export interface SyncUploadResult {
  connections: number
  groups: number
  bytes: number
}

/** WebDAV 连通性测试结果 */
export interface WebDavTestResult {
  ok: boolean
  message: string
  status?: number
}

/** 会话标签类型 */
export type TabType =
  | 'terminal'
  | 'sftp'
  | 'docker'
  | 'cron'
  | 'vnc'
  | 'monitor'
  | 'firewall'
  | 'system'

/** 会话标签 */
export interface SessionTab {
  id: string
  connectionId: string
  type: TabType
  /** 显示标题，如 web-prod-01 / SFTP / AI */
  title: string
}

/** 布局持久化（会话恢复） */
export interface LayoutState {
  tabs: SessionTab[]
  activeTabId: string | null
}

/** 文件条目（本地/远程通用） */
export interface FileInfo {
  name: string
  /** 完整路径 */
  path: string
  isDir: boolean
  size: number
  /** 修改时间 ms */
  mtime: number
  /** 权限（远程） */
  mode?: number
  symlink?: boolean
}

/** 远程文件历史版本（仅本机存储，条目内容通过 id 另读） */
export interface EditHistoryEntry {
  /** 版本 id，形如 1765412345678-a1b2c3d4 */
  id: string
  /** 保存时间 ms */
  savedAt: number
  /** 内容字节数 */
  size: number
}

/** SSH 会话信息（连接成功后回传） */
export interface SshSessionInfo {
  sessionId: string
  /** 协商的加密算法，如 aes256-ctr */
  cipher: string
  kex: string
  host: string
  port: number
  username: string
  /** VNC 会话专用：主进程 WS→TCP 桥的本地地址（ws://127.0.0.1:port） */
  wsUrl?: string
}

/** 远程服务器实时资源占用（CPU 1 秒采样，内存/磁盘快照） */
export interface SysStats {
  /** CPU 使用率 0-100 */
  cpu: number
  /** 内存使用率 0-100 */
  mem: number
  /** 内存已用 MB */
  memUsed: number
  /** 内存总量 MB */
  memTotal: number
  /** 磁盘使用率 0-100 */
  disk: number
  /** 磁盘已用 GB */
  diskUsed: number
  /** 磁盘总量 GB */
  diskTotal: number
}

/** SSH 一次性命令执行结果 */
export interface ExecResult {
  /** 退出码（0 成功） */
  code: number
  stdout: string
  stderr: string
}

/** Docker 容器（docker ps 解析结果） */
export interface DockerContainer {
  /** 短 ID */
  id: string
  name: string
  image: string
  /** running / exited / paused / restarting / created / dead */
  state: string
  /** 人类可读状态，如 "Up 2 hours" / "Exited (0) 3 days ago" */
  status: string
  /** 端口映射文本 */
  ports: string
  /** CPU 使用率，如 "1.23%" */
  cpu?: string
  /** 内存使用量，如 "12.34MiB / 1GiB" */
  mem?: string
}

/** Docker 镜像（docker images 解析结果） */
export interface DockerImage {
  /** 短 ID */
  id: string
  repository: string
  tag: string
  /** 人类可读大小，如 "123MB" */
  size: string
}

/** 传输方向 */
export type TransferDirection = 'upload' | 'download'

/** 传输状态 */
export type TransferStatus = 'pending' | 'active' | 'done' | 'error' | 'cancelled'

/** 传输任务 */
export interface TransferItem {
  id: string
  direction: TransferDirection
  connectionId: string
  localPath: string
  remotePath: string
  /** 显示名（文件名） */
  name: string
  size: number
  transferred: number
  status: TransferStatus
  /** 字节/秒 */
  speed: number
  error?: string
}

/** 自动更新事件（主进程 → 渲染进程） */
export interface UpdateEvent {
  type: 'checking' | 'available' | 'not-available' | 'progress' | 'downloaded' | 'error'
  payload?: {
    version?: string
    /** 0-100 */
    percent?: number
    transferred?: number
    total?: number
    bytesPerSecond?: number
    message?: string
  }
}

/** 配置一次性全量返回 */
export interface AllConfig {
  settings: AppSettings
  connections: Connection[]
  groups: ConnGroup[]
  layout: LayoutState | null
  dataDir: string
}

/** 默认设置 */
export const DEFAULT_SETTINGS: AppSettings = {
  language: 'zh-CN',
  theme: 'dark',
  restoreSession: false,
  autoUpdate: false,
  terminal: {
    fontFamily: "'Cascadia Mono', Consolas, 'Courier New', monospace",
    fontSize: 14,
    cursorStyle: 'block',
    cursorBlink: true,
    scrollback: 5000,
    bellStyle: 'none',
    editorMaxSizeMB: 2,
    highlight: {
      enabled: false,
      palette: [...DEFAULT_HIGHLIGHT_PALETTE],
      keywords: [],
    },
  },
  toolbar: {
    items: DEFAULT_TOOLBAR_ITEMS.map(i => ({ ...i })),
  },
  ssh: {
    keepaliveInterval: 30,
    connectTimeout: 15,
    compression: false,
    autoReconnect: true,
    transferConcurrency: 4,
    transferSpeedLimitKBps: 0,
    x11Display: '',
  },
  ai: {
    provider: 'deepseek',
    apiKey: '',
    baseUrl: 'https://api.deepseek.com/v1',
    model: 'deepseek-chat',
    mode: 'chat',
    approvalMode: 'manual',
    systemPrompt:
      '你是一名经验丰富的 Linux 运维与开发专家，内置在 SSH 客户端 mssh 中。' +
      '请简洁、准确地回答问题；涉及命令时优先给出可直接复制执行的代码块，' +
      '并注明适用场景与风险。回答使用与用户提问相同的语言。',
  },
  sync: {
    password: '',
    webdav: {
      url: '',
      username: '',
      password: '',
      remoteDir: 'mssh-sync',
      fileName: 'mssh-sync.mssh',
    },
  },
}
