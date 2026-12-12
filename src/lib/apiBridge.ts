/**
 * 渲染进程的唯一平台桥：用 `mygo generate` 生成的客户端实现 RendererApi。
 *
 * 页面与 store 仍然只依赖 `window.api`（@shared/api 的 RendererApi），因此
 * 从 Electron 迁移到 MyGo 不需要改动任何业务代码。生成的绑定类型与
 * @shared/types 的差异只在若干字面量联合与可选字段，统一在 fromGo / toGo 处断言。
 */
import { currentWindow, isMyGo, runtime } from 'mygo-runtime'
import type { RendererApi } from '@shared/api'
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
  SyncUploadResult,
  SysStats,
  TransferItem,
  UpdateEvent,
  WebDavSettings,
  WebDavTestResult,
} from '@shared/types'
import {
  Ai as AiBinding,
  App as AppBinding,
  Config as ConfigBinding,
  Local as LocalBinding,
  Sftp as SftpBinding,
  Ssh as SshBinding,
  Sync as SyncBinding,
  Update as UpdateBinding,
  events,
} from './mygo'

/** 把绑定返回的结构断言为 @shared/types 的类型（JSON 结构完全一致）。 */
const fromGo = <T>(value: unknown): T => value as T

/** 把 @shared/types 的参数断言为绑定期望的类型（JSON 结构完全一致）。 */
const toGo = <T>(value: unknown): T => value as T

/** 运行平台：非 MyGo 环境（浏览器里调样式）回退为 win32。 */
function currentPlatform(): RendererApi['platform'] {
  if (!isMyGo()) return 'win32'
  const p = runtime().platform
  return p === 'darwin' || p === 'linux' ? p : 'win32'
}

/**
 * 订阅终端输出。终端组件挂载晚于连接建立，主进程会先缓冲输出，
 * 这里先接上实时通道、再取回缓冲内容，保证不丢数据且顺序正确。
 */
function subscribeSshData(sessionId: string, cb: (data: string) => void): () => void {
  const pending: string[] = []
  let ready = false
  let disposed = false
  const off = events.sshData.on(p => {
    if (p.sessionId !== sessionId) return
    if (ready) cb(p.data)
    else pending.push(p.data)
  })
  void SshBinding.attach(sessionId)
    .then(early => {
      if (disposed) return
      if (early) cb(early)
      ready = true
      for (const chunk of pending) cb(chunk)
      pending.length = 0
    })
    .catch(() => {
      // 会话已断开：没有缓冲可补发，直接转为实时模式
      ready = true
      pending.length = 0
    })
  return () => {
    disposed = true
    off()
  }
}

/** 组装 window.api。 */
export function createMyGoApi(): RendererApi {
  return {
    platform: currentPlatform(),

    win: {
      minimize: () => void currentWindow.minimize(),
      maximize: () => void currentWindow.toggleMaximize(),
      close: () => void currentWindow.close(),
    },

    // ---- 配置持久化 ----
    getConfig: () => fromGo<Promise<AllConfig>>(ConfigBinding.get()),
    saveSettings: (settings: AppSettings) => ConfigBinding.saveSettings(toGo(settings)),
    saveConnection: (conn: Connection) => ConfigBinding.saveConnection(toGo(conn)),
    deleteConnection: (id: string) => ConfigBinding.deleteConnection(id),
    saveGroup: (group: ConnGroup) => ConfigBinding.saveGroup(toGo(group)),
    deleteGroup: (id: string) => ConfigBinding.deleteGroup(id),
    saveLayout: (layout: LayoutState) => ConfigBinding.saveLayout(toGo(layout)),
    openPath: (p: string) => AppBinding.openPath(p),
    pickPrivateKey: () => AppBinding.pickPrivateKey(),
    readPrivateKeyFile: (p: string) => AppBinding.readPrivateKeyFile(p),
    clipboardReadText: () => AppBinding.clipboardReadText(),
    clipboardWriteText: (text: string) => AppBinding.clipboardWriteText(text),

    // ---- 本地文件 ----
    localList: (dir: string) => fromGo<Promise<FileInfo[]>>(LocalBinding.list(dir)),
    localHome: () => LocalBinding.home(),
    localDesktop: () => LocalBinding.desktop(),
    localDrives: () => LocalBinding.drives(),
    localMkdir: (dir: string) => LocalBinding.mkdir(dir),
    localRm: (target: string) => LocalBinding.rm(target),
    localRename: (from: string, to: string) => LocalBinding.rename(from, to),
    localTouch: (p: string) => LocalBinding.touch(p),
    localExtract: (p: string) => LocalBinding.extract(p),

    // ---- 配置同步 ----
    syncExportFile: (password: string, scope) =>
      fromGo<Promise<SyncFileResult>>(SyncBinding.exportFile(password, scope)),
    syncImportFile: (password: string) =>
      fromGo<Promise<AllConfig | null>>(SyncBinding.importFile(password)),
    syncTestWebdav: (webdav: WebDavSettings) =>
      fromGo<Promise<WebDavTestResult>>(SyncBinding.testWebdav(toGo(webdav))),
    syncUploadWebdav: (password: string, webdav: WebDavSettings, scope) =>
      fromGo<Promise<SyncUploadResult>>(
        SyncBinding.uploadWebdav(password, toGo(webdav), scope),
      ),
    syncDownloadWebdav: (password: string, webdav: WebDavSettings, scope) =>
      fromGo<Promise<AllConfig>>(
        SyncBinding.downloadWebdav(password, toGo(webdav), scope),
      ),

    // ---- SSH ----
    sshConnect: (conn: Connection, sshSettings: SshSettings) =>
      fromGo<Promise<SshSessionInfo>>(SshBinding.connect(toGo(conn), toGo(sshSettings))),
    sshWrite: (sessionId: string, data: string) => void SshBinding.write(sessionId, data),
    sshResize: (sessionId: string, cols: number, rows: number) =>
      void SshBinding.resize(sessionId, cols, rows),
    sshDisconnect: (sessionId: string) => SshBinding.disconnect(sessionId),
    sshStats: (sessionId: string) => fromGo<Promise<SysStats>>(SshBinding.stats(sessionId)),
    sshExec: (sessionId: string, command: string) =>
      fromGo<Promise<ExecResult>>(SshBinding.exec(sessionId, command)),
    sshExecStream: (sessionId: string, command: string) =>
      SshBinding.execStream(sessionId, command),
    sshStreamKill: (streamId: string) => void SshBinding.streamKill(streamId),
    onSshStreamData: cb =>
      events.sshStreamData.on(p => cb(p.streamId, p.data, p.kind === 'stderr' ? 'stderr' : 'stdout')),
    onSshStreamClose: cb => events.sshStreamClose.on(p => cb(p.streamId, p.code)),
    onSshData: subscribeSshData,
    onSshExit: (sessionId: string, cb) =>
      events.sshExit.on(p => {
        if (p.sessionId === sessionId) cb(p.reason)
      }),
    onAnySshExit: cb => events.sshExit.on(p => cb(p.sessionId, p.reason)),
    onSshX11Error: cb => events.sshX11Error.on(p => cb(p.sessionId, p.target)),

    // ---- SFTP ----
    sftpList: (sessionId: string, dir: string) =>
      fromGo<Promise<FileInfo[]>>(SftpBinding.list(sessionId, dir)),
    sftpMkdir: (sessionId: string, dir: string) => SftpBinding.mkdir(sessionId, dir),
    sftpRm: (sessionId: string, target: string) => SftpBinding.rm(sessionId, target),
    sftpRename: (sessionId: string, from: string, to: string) =>
      SftpBinding.rename(sessionId, from, to),
    sftpMove: (sessionId: string, paths: string[], targetDir: string) =>
      SftpBinding.move(sessionId, paths, targetDir),
    sftpChmodExec: (sessionId: string, paths: string[]) =>
      SftpBinding.chmodExec(sessionId, paths),
    sftpRealpath: (sessionId: string, p: string) => SftpBinding.realpath(sessionId, p),
    sftpHome: (sessionId: string) => SftpBinding.home(sessionId),
    sftpReadFile: (sessionId: string, p: string) => SftpBinding.readFile(sessionId, p),
    sftpWriteFile: (sessionId: string, p: string, content: string, previousContent?: string) =>
      SftpBinding.writeFile(sessionId, p, content, previousContent ?? ''),
    sftpHistoryList: (sessionId: string, p: string) =>
      fromGo<Promise<EditHistoryEntry[]>>(SftpBinding.historyList(sessionId, p)),
    sftpHistoryRead: (sessionId: string, p: string, entryId: string) =>
      SftpBinding.historyRead(sessionId, p, entryId),
    sftpHistoryClear: (sessionId: string, p: string) => SftpBinding.historyClear(sessionId, p),
    sftpTouch: (sessionId: string, p: string) => SftpBinding.touch(sessionId, p),
    sftpExtract: (sessionId: string, p: string) =>
      SftpBinding.extract(sessionId, p).then(() => undefined),
    sftpHasUnzip: (sessionId: string) => SftpBinding.hasUnzip(sessionId),
    sftpHasTar: (sessionId: string) => SftpBinding.hasTar(sessionId),
    sftpInstallUnzipStream: (sessionId: string) => SftpBinding.installUnzipStream(sessionId),
    sftpInstallTarStream: (sessionId: string) => SftpBinding.installTarStream(sessionId),
    sftpUpload: (sessionId: string, localPaths: string[], remoteDir: string) =>
      SftpBinding.upload(sessionId, localPaths, remoteDir),
    sftpDownload: (sessionId: string, remotePaths: string[], localDir: string) =>
      SftpBinding.download(sessionId, remotePaths, localDir),
    sftpUploadPack: (sessionId: string, localPaths: string[], remoteDir: string) =>
      SftpBinding.uploadPack(sessionId, localPaths, remoteDir),
    sftpDownloadPack: (sessionId: string, remotePaths: string[], localDir: string) =>
      SftpBinding.downloadPack(sessionId, remotePaths, localDir),
    cancelTransfer: (id: string) => SftpBinding.cancelTransfer(id),
    onTransfer: cb => events.transferProgress.on(p => cb(fromGo<TransferItem>(p))),
    onSftpConflict: cb =>
      events.sftpConflictRequest.on(p =>
        cb({
          token: p.token,
          target: p.target === 'local' ? 'local' : 'remote',
          name: p.name,
          dir: p.dir,
          showCheckbox: p.showCheckbox,
        }),
      ),
    sftpConflictReply: (token, result) => {
      void SftpBinding.conflictReply(
        token,
        result === 'cancel'
          ? { action: 'cancel', applyAll: false, cancel: true }
          : { action: result.action, applyAll: result.applyAll },
      )
    },

    // ---- AI ----
    aiStart: (payload: AiStartPayload) => AiBinding.start(toGo(payload)),
    aiAbort: (reqId: string) => void AiBinding.abort(reqId),
    aiToolReply: (reqId: string, toolCallId: string, approved: boolean) =>
      void AiBinding.toolReply(reqId, toolCallId, approved),
    aiTest: (ai: AiSettings) => fromGo<Promise<AiTestResult>>(AiBinding.test(toGo(ai))),
    onAiDelta: cb => events.aiDelta.on(p => cb(p.reqId, p.delta)),
    onAiDone: cb => events.aiDone.on(p => cb(p.reqId)),
    onAiError: cb => events.aiError.on(p => cb(p.reqId, p.message)),
    onAiTool: cb => events.aiTool.on(p => cb(p.reqId, fromGo<AiToolCall>(p.call))),
    onAiToolResult: cb =>
      events.aiToolResult.on(p =>
        cb(p.reqId, p.toolCallId, p.status as AiToolStatus, p.output),
      ),

    // ---- 自动更新 ----
    updateActive: () => UpdateBinding.active(),
    updateCheck: () => UpdateBinding.check(),
    updateDownload: () => UpdateBinding.download(),
    updateInstall: () => UpdateBinding.install(),
    onUpdateEvent: cb => events.updateEvent.on(e => cb(fromGo<UpdateEvent>(e))),
  }
}