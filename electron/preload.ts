import { contextBridge, ipcRenderer, webUtils } from 'electron'
import type { IpcRendererEvent } from 'electron'
import type { RendererApi } from './shared/api'

/** 需要透传的事件订阅（返回卸载函数所需 listener） */
function listener<A extends unknown[]>(cb: (...args: A) => void) {
  return (_e: IpcRendererEvent, ...args: A) => cb(...args)
}

const api: RendererApi = {
  platform: process.platform,

  win: {
    minimize: () => ipcRenderer.invoke('win:min'),
    maximize: () => ipcRenderer.invoke('win:max'),
    close: () => ipcRenderer.invoke('win:close'),
  },

  getConfig: () => ipcRenderer.invoke('config:get'),
  saveSettings: settings => ipcRenderer.invoke('config:saveSettings', settings),
  saveConnection: conn => ipcRenderer.invoke('conn:save', conn),
  deleteConnection: id => ipcRenderer.invoke('conn:delete', id),
  saveGroup: group => ipcRenderer.invoke('group:save', group),
  deleteGroup: id => ipcRenderer.invoke('group:delete', id),
  saveLayout: layout => ipcRenderer.invoke('layout:save', layout),
  openPath: p => ipcRenderer.invoke('app:openPath', p),
  pickPrivateKey: () => ipcRenderer.invoke('app:pickPrivateKey'),
  readPrivateKeyFile: p => ipcRenderer.invoke('app:readPrivateKeyFile', p),
  pathForFile: file => webUtils.getPathForFile(file),
  clipboardReadText: () => ipcRenderer.invoke('clipboard:readText'),
  clipboardWriteText: text => ipcRenderer.invoke('clipboard:writeText', text),

  syncExportFile: (password, scope) => ipcRenderer.invoke('sync:exportFile', password, scope),
  syncImportFile: password => ipcRenderer.invoke('sync:importFile', password),
  syncTestWebdav: webdav => ipcRenderer.invoke('sync:testWebdav', webdav),
  syncUploadWebdav: (password, webdav, scope) =>
    ipcRenderer.invoke('sync:uploadWebdav', password, webdav, scope),
  syncDownloadWebdav: (password, webdav, scope) =>
    ipcRenderer.invoke('sync:downloadWebdav', password, webdav, scope),

  sshConnect: (conn, sshSettings) => ipcRenderer.invoke('ssh:connect', conn, sshSettings),
  sshWrite: (sessionId, data) => ipcRenderer.invoke('ssh:write', sessionId, data),
  sshResize: (sessionId, cols, rows) => ipcRenderer.invoke('ssh:resize', sessionId, cols, rows),
  sshDisconnect: sessionId => ipcRenderer.invoke('ssh:disconnect', sessionId),
  sshStats: sessionId => ipcRenderer.invoke('ssh:stats', sessionId),
  sshExec: (sessionId, command) => ipcRenderer.invoke('ssh:exec', sessionId, command),
  sshExecStream: (sessionId, command) =>
    ipcRenderer.invoke('ssh:execStream', sessionId, command),
  sshStreamKill: streamId => ipcRenderer.invoke('ssh:streamKill', streamId),
  onSshStreamData: cb => {
    const l = listener<[string, string, 'stdout' | 'stderr']>((id, data, kind) =>
      cb(id, data, kind),
    )
    ipcRenderer.on('ssh:stream:data', l)
    return () => ipcRenderer.off('ssh:stream:data', l)
  },
  onSshStreamClose: cb => {
    const l = listener<[string, number]>((id, code) => cb(id, code))
    ipcRenderer.on('ssh:stream:close', l)
    return () => ipcRenderer.off('ssh:stream:close', l)
  },
  onSshData: (sessionId, cb) => {
    const l = listener<[string, string]>((id, data) => {
      if (id === sessionId) cb(data)
    })
    ipcRenderer.on('ssh:data', l)
    return () => ipcRenderer.off('ssh:data', l)
  },
  onSshExit: (sessionId, cb) => {
    const l = listener<[string, string]>((id, reason) => {
      if (id === sessionId) cb(reason)
    })
    ipcRenderer.on('ssh:exit', l)
    return () => ipcRenderer.off('ssh:exit', l)
  },
  onAnySshExit: cb => {
    const l = listener<[string, string]>((id, reason) => cb(id, reason))
    ipcRenderer.on('ssh:exit', l)
    return () => ipcRenderer.off('ssh:exit', l)
  },
  onSshX11Error: cb => {
    const l = listener<[string, string]>((id, target) => cb(id, target))
    ipcRenderer.on('ssh:x11:error', l)
    return () => ipcRenderer.off('ssh:x11:error', l)
  },

  sftpList: (sessionId, dir) => ipcRenderer.invoke('sftp:list', sessionId, dir),
  sftpMkdir: (sessionId, dir) => ipcRenderer.invoke('sftp:mkdir', sessionId, dir),
  sftpRm: (sessionId, target) => ipcRenderer.invoke('sftp:rm', sessionId, target),
  sftpRename: (sessionId, from, to) => ipcRenderer.invoke('sftp:rename', sessionId, from, to),
  sftpMove: (sessionId, paths, targetDir) =>
    ipcRenderer.invoke('sftp:move', sessionId, paths, targetDir),
  sftpChmodExec: (sessionId, paths) => ipcRenderer.invoke('sftp:chmodExec', sessionId, paths),
  sftpRealpath: (sessionId, p) => ipcRenderer.invoke('sftp:realpath', sessionId, p),
  sftpHome: sessionId => ipcRenderer.invoke('sftp:home', sessionId),
  sftpReadFile: (sessionId, remotePath) => ipcRenderer.invoke('sftp:readFile', sessionId, remotePath),
  sftpWriteFile: (sessionId, remotePath, content, previousContent) =>
    ipcRenderer.invoke('sftp:writeFile', sessionId, remotePath, content, previousContent),
  sftpHistoryList: (sessionId, remotePath) =>
    ipcRenderer.invoke('sftp:historyList', sessionId, remotePath),
  sftpHistoryRead: (sessionId, remotePath, entryId) =>
    ipcRenderer.invoke('sftp:historyRead', sessionId, remotePath, entryId),
  sftpHistoryClear: (sessionId, remotePath) =>
    ipcRenderer.invoke('sftp:historyClear', sessionId, remotePath),
  sftpTouch: (sessionId, remotePath) => ipcRenderer.invoke('sftp:touch', sessionId, remotePath),
  sftpExtract: (sessionId, remotePath) => ipcRenderer.invoke('sftp:extract', sessionId, remotePath),
  sftpHasUnzip: sessionId => ipcRenderer.invoke('sftp:hasUnzip', sessionId),
  sftpHasTar: sessionId => ipcRenderer.invoke('sftp:hasTar', sessionId),
  sftpInstallUnzipStream: sessionId => ipcRenderer.invoke('sftp:installUnzipStream', sessionId),
  sftpInstallTarStream: sessionId => ipcRenderer.invoke('sftp:installTarStream', sessionId),
  sftpUpload: (sessionId, localPaths, remoteDir) =>
    ipcRenderer.invoke('sftp:upload', sessionId, localPaths, remoteDir),
  sftpDownload: (sessionId, remotePaths, localDir) =>
    ipcRenderer.invoke('sftp:download', sessionId, remotePaths, localDir),
  sftpUploadPack: (sessionId, localPaths, remoteDir) =>
    ipcRenderer.invoke('sftp:uploadPack', sessionId, localPaths, remoteDir),
  sftpDownloadPack: (sessionId, remotePaths, localDir) =>
    ipcRenderer.invoke('sftp:downloadPack', sessionId, remotePaths, localDir),
  cancelTransfer: id => ipcRenderer.invoke('sftp:cancelTransfer', id),
  onTransfer: cb => {
    const handler = (_e: IpcRendererEvent, item: Parameters<typeof cb>[0]) => cb(item)
    ipcRenderer.on('transfer:progress', handler)
    return () => ipcRenderer.off('transfer:progress', handler)
  },
  onSftpConflict: cb => {
    const handler = (_e: IpcRendererEvent, req: Parameters<typeof cb>[0]) => cb(req)
    ipcRenderer.on('sftp:conflict:request', handler)
    return () => ipcRenderer.off('sftp:conflict:request', handler)
  },
  sftpConflictReply: (token, result) =>
    ipcRenderer.invoke('sftp:conflict:reply', token, result),

  localList: dir => ipcRenderer.invoke('local:list', dir),
  localHome: () => ipcRenderer.invoke('local:home'),
  localDesktop: () => ipcRenderer.invoke('local:desktop'),
  localDrives: () => ipcRenderer.invoke('local:drives'),
  localMkdir: dir => ipcRenderer.invoke('local:mkdir', dir),
  localRm: target => ipcRenderer.invoke('local:rm', target),
  localRename: (from, to) => ipcRenderer.invoke('local:rename', from, to),
  localTouch: p => ipcRenderer.invoke('local:touch', p),
  localExtract: p => ipcRenderer.invoke('local:extract', p),

  aiStart: payload => ipcRenderer.invoke('ai:start', payload),
  aiAbort: reqId => ipcRenderer.invoke('ai:abort', reqId),
  aiToolReply: (reqId, toolCallId, approved) =>
    ipcRenderer.invoke('ai:toolReply', reqId, toolCallId, approved),
  aiTest: ai => ipcRenderer.invoke('ai:test', ai),
  onAiDelta: cb => {
    const l = listener<[string, string]>((id, delta) => cb(id, delta))
    ipcRenderer.on('ai:delta', l)
    return () => ipcRenderer.off('ai:delta', l)
  },
  onAiDone: cb => {
    const l = listener<[string]>(id => cb(id))
    ipcRenderer.on('ai:done', l)
    return () => ipcRenderer.off('ai:done', l)
  },
  onAiError: cb => {
    const l = listener<[string, string]>((id, msg) => cb(id, msg))
    ipcRenderer.on('ai:error', l)
    return () => ipcRenderer.off('ai:error', l)
  },
  onAiTool: cb => {
    const l = listener<Parameters<typeof cb>>((id, call) => cb(id, call))
    ipcRenderer.on('ai:tool', l)
    return () => ipcRenderer.off('ai:tool', l)
  },
  onAiToolResult: cb => {
    const l = listener<Parameters<typeof cb>>((id, toolCallId, status, output) =>
      cb(id, toolCallId, status, output),
    )
    ipcRenderer.on('ai:toolResult', l)
    return () => ipcRenderer.off('ai:toolResult', l)
  },

  updateActive: () => ipcRenderer.invoke('update:active'),
  updateCheck: () => ipcRenderer.invoke('update:check'),
  updateDownload: () => ipcRenderer.invoke('update:download'),
  updateInstall: () => ipcRenderer.invoke('update:install'),
  onUpdateEvent: cb => {
    const l = listener<[Parameters<typeof cb>[0]]>(e => cb(e))
    ipcRenderer.on('update:event', l)
    return () => ipcRenderer.off('update:event', l)
  },
}

contextBridge.exposeInMainWorld('api', api)
