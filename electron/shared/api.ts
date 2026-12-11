import type {
  AiSettings,
  AiStartPayload,
  AiTestResult,
  AiToolCall,
  AiToolStatus,
  AllConfig,
  AppSettings,
  ConnGroup,
  Connection,
  EditHistoryEntry,
  ExecResult,
  FileInfo,
  LayoutState,
  SshSessionInfo,
  SshSettings,
  SyncFileResult,
  SyncScope,
  SyncUploadResult,
  SysStats,
  TransferItem,
  UpdateEvent,
  WebDavSettings,
  WebDavTestResult,
} from './types'

/** 通过系统对话框选中的私钥文件（content 为私钥明文内容，由渲染进程交给主进程加密保存） */
export interface PickedPrivateKey {
  path: string
  name: string
  content: string
}

/** preload 通过 contextBridge 暴露给渲染进程的 API（主/渲染共享类型） */
export interface RendererApi {
  /** 运行平台 */
  platform: NodeJS.Platform
  /** 窗口控制（自定义标题栏） */
  win: {
    minimize: () => void
    maximize: () => void
    close: () => void
  }

  // ---- 配置持久化 ----
  getConfig: () => Promise<AllConfig>
  saveSettings: (settings: AppSettings) => Promise<void>
  saveConnection: (conn: Connection) => Promise<void>
  deleteConnection: (id: string) => Promise<void>
  saveGroup: (group: ConnGroup) => Promise<void>
  deleteGroup: (id: string) => Promise<void>
  saveLayout: (layout: LayoutState) => Promise<void>
  openPath: (p: string) => Promise<boolean>
  /** 系统对话框选择私钥文件并读取内容 */
  pickPrivateKey: () => Promise<PickedPrivateKey | null>
  /** 读取指定路径的私钥内容（用于兼容旧版按路径保存的连接） */
  readPrivateKeyFile: (path: string) => Promise<string>
  /** 拖拽文件 → 真实磁盘路径 */
  pathForFile: (file: File) => string
  /** 剪贴板 */
  clipboardReadText: () => Promise<string>
  clipboardWriteText: (text: string) => Promise<void>

  // ---- 配置同步 ----
  /** 导出加密备份文件，取消时 canceled=true */
  syncExportFile: (password: string, scope: SyncScope) => Promise<SyncFileResult>
  /** 从备份文件导入并按连接 ID 合并，取消时返回 null */
  syncImportFile: (password: string) => Promise<AllConfig | null>
  /** 测试 WebDAV 连通性 */
  syncTestWebdav: (webdav: WebDavSettings) => Promise<WebDavTestResult>
  /** 上传加密配置到 WebDAV */
  syncUploadWebdav: (
    password: string,
    webdav: WebDavSettings,
    scope: SyncScope,
  ) => Promise<SyncUploadResult>
  /** 从 WebDAV 下载并合并配置 */
  syncDownloadWebdav: (
    password: string,
    webdav: WebDavSettings,
    scope: SyncScope,
  ) => Promise<AllConfig>

  // ---- SSH ----
  sshConnect: (conn: Connection, sshSettings: SshSettings) => Promise<SshSessionInfo>
  sshWrite: (sessionId: string, data: string) => void
  sshResize: (sessionId: string, cols: number, rows: number) => void
  sshDisconnect: (sessionId: string) => Promise<void>
  /** 获取远程服务器 CPU/内存/磁盘占用（阻塞约 1.5 秒） */
  sshStats: (sessionId: string) => Promise<SysStats>
  /** 通过 SSH 执行一次性命令，返回 stdout/stderr/退出码 */
  sshExec: (sessionId: string, command: string) => Promise<ExecResult>
  /** 启动流式命令（日志跟随 / compose 长任务），返回 streamId */
  sshExecStream: (sessionId: string, command: string) => Promise<string>
  /** 终止流式命令 */
  sshStreamKill: (streamId: string) => void
  /** 流式命令输出订阅（kind: stdout/stderr），返回取消订阅函数 */
  onSshStreamData: (
    cb: (streamId: string, data: string, kind: 'stdout' | 'stderr') => void,
  ) => () => void
  /** 流式命令结束订阅，返回取消订阅函数 */
  onSshStreamClose: (cb: (streamId: string, code: number) => void) => () => void
  /** 返回取消订阅函数 */
  onSshData: (sessionId: string, cb: (data: string) => void) => () => void
  /** 会话退出订阅（reason 为可读断开原因），返回取消订阅函数 */
  onSshExit: (sessionId: string, cb: (reason: string) => void) => () => void
  /** 全局 SSH 退出事件（不过滤会话），返回取消订阅函数 */
  onAnySshExit: (cb: (sessionId: string, reason: string) => void) => () => void
  /** X11 转发：本地 X 服务器不可达通知（target 为尝试连接的地址），返回取消订阅函数 */
  onSshX11Error: (cb: (sessionId: string, target: string) => void) => () => void

  // ---- SFTP（远程） ----
  sftpList: (sessionId: string, dir: string) => Promise<FileInfo[]>
  sftpMkdir: (sessionId: string, dir: string) => Promise<void>
  sftpRm: (sessionId: string, path: string) => Promise<void>
  sftpRename: (sessionId: string, from: string, to: string) => Promise<void>
  /** 远程批量移动（文件/文件夹 rename；同名冲突询问，目录覆盖为合并），返回实际移动条目数 */
  sftpMove: (sessionId: string, paths: string[], targetDir: string) => Promise<number>
  /** 批量添加执行权限（保留原有读写位，仅补 u+x/g+x/o+x），返回成功条目数 */
  sftpChmodExec: (sessionId: string, paths: string[]) => Promise<number>
  sftpRealpath: (sessionId: string, path: string) => Promise<string>
  sftpHome: (sessionId: string) => Promise<string>
  /** 读取远程文本文件（>2MB 或二进制会抛错） */
  sftpReadFile: (sessionId: string, path: string) => Promise<string>
  /** 写入文本到远程文件（覆盖）；previousContent 提供时留存为历史版本 */
  sftpWriteFile: (
    sessionId: string,
    path: string,
    content: string,
    previousContent?: string,
  ) => Promise<void>
  /** 列出远程文件的历史版本（新 → 旧） */
  sftpHistoryList: (sessionId: string, path: string) => Promise<EditHistoryEntry[]>
  /** 读取指定历史版本内容 */
  sftpHistoryRead: (sessionId: string, path: string, entryId: string) => Promise<string>
  /** 清空远程文件的全部历史版本 */
  sftpHistoryClear: (sessionId: string, path: string) => Promise<void>
  /** 创建空远程文件 */
  sftpTouch: (sessionId: string, path: string) => Promise<void>
  /** 远程解压（解压到同目录） */
  sftpExtract: (sessionId: string, path: string) => Promise<void>
  /** 检测远程是否已安装 unzip */
  sftpHasUnzip: (sessionId: string) => Promise<boolean>
  /** 检测远程是否已安装 tar（打包传输依赖） */
  sftpHasTar: (sessionId: string) => Promise<boolean>
  /** 远程流式安装 unzip（实时输出通过 onSshStreamData/onSshStreamClose 推送） */
  sftpInstallUnzipStream: (sessionId: string) => Promise<string>
  /** 远程流式安装 tar（实时输出通过 onSshStreamData/onSshStreamClose 推送） */
  sftpInstallTarStream: (sessionId: string) => Promise<string>
  /** 上传（支持目录递归），返回传输任务 id 列表 */
  sftpUpload: (sessionId: string, localPaths: string[], remoteDir: string) => Promise<string[]>
  sftpDownload: (sessionId: string, remotePaths: string[], localDir: string) => Promise<string[]>
  /** 打包上传：本地 tar.gz 上传后远程解压，返回传输任务 id */
  sftpUploadPack: (sessionId: string, localPaths: string[], remoteDir: string) => Promise<string>
  /** 打包下载：远程打包为 tar.gz 后下载，返回传输任务 id 列表 */
  sftpDownloadPack: (
    sessionId: string,
    remotePaths: string[],
    localDir: string,
  ) => Promise<string[]>
  /** 取消传输任务（等待中立即取消；进行中的中断后续写入） */
  cancelTransfer: (id: string) => Promise<boolean>
  /** 传输进度事件（返回取消订阅函数） */
  onTransfer: (cb: (item: TransferItem) => void) => () => void
  /** 主进程请求渲染进程弹出 SFTP 同名冲突询问（返回取消订阅函数） */
  onSftpConflict: (
    cb: (req: {
      token: string
      target: 'remote' | 'local'
      name: string
      dir: string
      showCheckbox: boolean
    }) => void,
  ) => () => void
  /** 回复主进程的 SFTP 冲突询问结果 */
  sftpConflictReply: (
    token: string,
    result: { action: 'overwrite' | 'rename' | 'skip'; applyAll: boolean } | 'cancel',
  ) => void

  // ---- 本地文件 ----
  localList: (dir: string) => Promise<FileInfo[]>
  localHome: () => Promise<string>
  localDesktop: () => Promise<string>
  localDrives: () => Promise<string[]>
  localMkdir: (path: string) => Promise<void>
  localRm: (path: string) => Promise<void>
  localRename: (from: string, to: string) => Promise<void>
  /** 创建空本地文件 */
  localTouch: (path: string) => Promise<void>
  /** 本地解压（解压到同目录） */
  localExtract: (path: string) => Promise<void>

  // ---- AI 对话（OpenAI 兼容接口，主进程代理流式请求，避免 CORS 并保护 Key） ----
  /** 发起流式对话，返回请求 id；增量经 onAiDelta/onAiDone/onAiError 推送 */
  aiStart: (payload: AiStartPayload) => Promise<string>
  /** 中止进行中的对话 */
  aiAbort: (reqId: string) => void
  /** 代理模式：对工具调用做出允许/拒绝决定 */
  aiToolReply: (reqId: string, toolCallId: string, approved: boolean) => void
  /** 用当前配置做连通性测试（非流式最小请求），成功带回一句模型回复 */
  aiTest: (ai: AiSettings) => Promise<AiTestResult>
  /** 模型输出增量订阅，返回取消订阅函数 */
  onAiDelta: (cb: (reqId: string, delta: string) => void) => () => void
  /** 对话正常结束（含主动中止）订阅，返回取消订阅函数 */
  onAiDone: (cb: (reqId: string) => void) => () => void
  /** 对话失败订阅，返回取消订阅函数 */
  onAiError: (cb: (reqId: string, message: string) => void) => () => void
  /** 代理模式：模型请求调用工具（等待用户确认），返回取消订阅函数 */
  onAiTool: (cb: (reqId: string, call: AiToolCall) => void) => () => void
  /** 代理模式：工具调用结果（按工具调用 id 更新卡片），返回取消订阅函数 */
  onAiToolResult: (
    cb: (reqId: string, toolCallId: string, status: AiToolStatus, output: string) => void,
  ) => () => void

  // ---- 自动更新 ----
  /** 更新器是否可用（dev / 未签名环境为 false） */
  updateActive: () => Promise<boolean>
  /** 检查更新，返回最新版本号；不可用或失败返回 null（事件里会有错误详情） */
  updateCheck: () => Promise<string | null>
  updateDownload: () => Promise<void>
  /** 退出并安装已下载的更新 */
  updateInstall: () => Promise<void>
  /** 更新事件订阅（返回取消订阅函数） */
  onUpdateEvent: (cb: (e: UpdateEvent) => void) => () => void
}
