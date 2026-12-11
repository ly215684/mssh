import { ipcMain } from 'electron'
import * as sftp from '../services/sftpService'
import {
  clearSnapshots,
  listSnapshots,
  readSnapshot,
} from '../services/editHistoryService'
import { getSession } from '../services/sshService'

/** 历史记录按主机隔离，需由当前会话解析主机信息 */
function infoOf(sessionId: string) {
  const session = getSession(sessionId)
  if (!session) throw new Error('SSH 会话不存在或已断开')
  return session.info
}

export function registerSftpIpc() {
  ipcMain.handle('sftp:list', (_e, sessionId: string, dir: string) => sftp.list(sessionId, dir))
  ipcMain.handle('sftp:mkdir', (_e, sessionId: string, dir: string) => sftp.mkdir(sessionId, dir))
  ipcMain.handle('sftp:rm', (_e, sessionId: string, target: string) => sftp.rm(sessionId, target))
  ipcMain.handle('sftp:rename', (_e, sessionId: string, from: string, to: string) =>
    sftp.rename(sessionId, from, to),
  )
  ipcMain.handle('sftp:move', (_e, sessionId: string, paths: string[], targetDir: string) =>
    sftp.move(sessionId, paths, targetDir),
  )
  ipcMain.handle('sftp:chmodExec', (_e, sessionId: string, paths: string[]) =>
    sftp.chmodExec(sessionId, paths),
  )
  ipcMain.handle('sftp:realpath', (_e, sessionId: string, p: string) => sftp.realpath(sessionId, p))
  ipcMain.handle('sftp:home', (_e, sessionId: string) => sftp.home(sessionId))
  // 文本文件读写（用于远程编辑）
  ipcMain.handle('sftp:readFile', (_e, sessionId: string, remotePath: string) =>
    sftp.readFile(sessionId, remotePath),
  )
  ipcMain.handle(
    'sftp:writeFile',
    (_e, sessionId: string, remotePath: string, content: string, previousContent?: string) =>
      sftp.writeFile(sessionId, remotePath, content, previousContent),
  )
  // 编辑历史（仅本机版本快照）
  ipcMain.handle('sftp:historyList', (_e, sessionId: string, remotePath: string) =>
    listSnapshots(infoOf(sessionId), remotePath),
  )
  ipcMain.handle(
    'sftp:historyRead',
    (_e, sessionId: string, remotePath: string, entryId: string) =>
      readSnapshot(infoOf(sessionId), remotePath, entryId),
  )
  ipcMain.handle('sftp:historyClear', (_e, sessionId: string, remotePath: string) =>
    clearSnapshots(infoOf(sessionId), remotePath),
  )
  ipcMain.handle('sftp:touch', (_e, sessionId: string, remotePath: string) => sftp.touch(sessionId, remotePath))
  ipcMain.handle('sftp:extract', (_e, sessionId: string, remotePath: string) =>
    sftp.extract(sessionId, remotePath),
  )
  ipcMain.handle('sftp:hasUnzip', (_e, sessionId: string) => sftp.hasUnzip(sessionId))
  ipcMain.handle('sftp:hasTar', (_e, sessionId: string) => sftp.hasTar(sessionId))
  ipcMain.handle('sftp:installUnzipStream', (_e, sessionId: string) =>
    sftp.installUnzipStream(sessionId),
  )
  ipcMain.handle('sftp:installTarStream', (_e, sessionId: string) =>
    sftp.installTarStream(sessionId),
  )
  ipcMain.handle('sftp:upload', (_e, sessionId: string, localPaths: string[], remoteDir: string) =>
    sftp.upload(sessionId, localPaths, remoteDir),
  )
  ipcMain.handle(
    'sftp:download',
    (_e, sessionId: string, remotePaths: string[], localDir: string) =>
      sftp.download(sessionId, remotePaths, localDir),
  )
  // 打包压缩传输（本地/远程 tar.gz 一次传输）
  ipcMain.handle(
    'sftp:uploadPack',
    (_e, sessionId: string, localPaths: string[], remoteDir: string) =>
      sftp.uploadPack(sessionId, localPaths, remoteDir),
  )
  ipcMain.handle(
    'sftp:downloadPack',
    (_e, sessionId: string, remotePaths: string[], localDir: string) =>
      sftp.downloadPack(sessionId, remotePaths, localDir),
  )
  ipcMain.handle('sftp:cancelTransfer', (_e, id: string) => sftp.cancelTransfer(id))
  ipcMain.handle(
    'sftp:conflict:reply',
    (_e, token: string, result: { action: 'overwrite' | 'rename' | 'skip'; applyAll: boolean } | 'cancel') =>
      sftp.resolveConflict(token, result),
  )
}
