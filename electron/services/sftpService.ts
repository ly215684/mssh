import type { SFTPWrapper, Stats, OpenMode } from 'ssh2'
import { randomUUID } from 'node:crypto'
import { execFile } from 'node:child_process'
import os from 'node:os'
import fsp from 'node:fs/promises'
import path from 'node:path'
import { promisify } from 'node:util'
import { BrowserWindow } from 'electron'
import type { FileInfo, TransferItem } from '../shared/types'
import { getAll } from './configStore'
import { recordSnapshot } from './editHistoryService'
import { execCommand, execStream, getSession, onSessionClosed, type SshSession } from './sshService'
import { sortEntries } from './localFs'

const execFileAsync = promisify(execFile)

function asSession(id: string): SshSession | undefined {
  return getSession(id)
}

/** POSIX 单引号转义（远程命令参数） */
function sq(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`
}

/** 远程路径的父目录 */
function remoteDirname(p: string): string {
  const clean = p.replace(/\/+$/, '')
  const i = clean.lastIndexOf('/')
  return i <= 0 ? '/' : clean.slice(0, i)
}

function broadcast(channel: string, ...args: unknown[]) {
  for (const win of BrowserWindow.getAllWindows()) {
    if (!win.isDestroyed()) win.webContents.send(channel, ...args)
  }
}

/** 获取（并缓存）sftp 子系统 */
export function getSftp(sessionId: string): Promise<SFTPWrapper> {
  const session = asSession(sessionId)
  if (!session) return Promise.reject(new Error('SSH 会话不存在或已断开'))
  if (session.sftp) return Promise.resolve(session.sftp)
  return new Promise((resolve, reject) => {
    session.conn.sftp((err, sftp) => {
      if (err) return reject(err)
      session.sftp = sftp
      resolve(sftp)
    })
  })
}

// ---------- 目录操作 ----------

export function list(sessionId: string, dir: string): Promise<FileInfo[]> {
  return getSftp(sessionId).then(
    sftp =>
      new Promise((resolve, reject) => {
        sftp.readdir(dir, (err, entries) => {
          if (err) return reject(err)
          const infos: FileInfo[] = entries.map(e => ({
            name: e.filename,
            path: joinRemote(dir, e.filename),
            isDir: e.attrs.isDirectory(),
            size: Number(e.attrs.size ?? 0),
            mtime: (e.attrs.mtime ?? 0) * 1000,
            mode: e.attrs.mode,
            symlink: e.attrs.isSymbolicLink(),
          }))
          resolve(sortEntries(infos))
        })
      }),
  )
}

export async function mkdir(sessionId: string, dir: string): Promise<void> {
  const sftp = await getSftp(sessionId)
  await ensureRemoteDir(sftp, dir)
}

export function rm(sessionId: string, target: string): Promise<void> {
  return getSftp(sessionId).then(
    sftp =>
      new Promise((resolve, reject) => {
        sftp.lstat(target, (err, stats) => {
          if (err) return reject(err)
          if (stats.isDirectory()) {
            rmRemoteDir(sftp, target).then(resolve, reject)
          } else {
            sftp.unlink(target, e => (e ? reject(e) : resolve()))
          }
        })
      }),
  )
}

async function rmRemoteDir(sftp: SFTPWrapper, dir: string): Promise<void> {
  const entries = await new Promise<{ filename: string }[]>((resolve, reject) => {
    sftp.readdir(dir, (err, list) => (err ? reject(err) : resolve(list)))
  })
  for (const e of entries) {
    const child = joinRemote(dir, e.filename)
    await new Promise<void>((resolve, reject) => {
      sftp.lstat(child, (err, stats) => {
        if (err) return reject(err)
        if (stats.isDirectory()) {
          rmRemoteDir(sftp, child).then(resolve, reject)
        } else {
          sftp.unlink(child, x => (x ? reject(x) : resolve()))
        }
      })
    })
  }
  await new Promise<void>((resolve, reject) => {
    sftp.rmdir(dir, err => (err ? reject(err) : resolve()))
  })
}

export function rename(sessionId: string, from: string, to: string): Promise<void> {
  return getSftp(sessionId).then(
    sftp =>
      new Promise((resolve, reject) => {
        sftp.rename(from, to, err => (err ? reject(err) : resolve()))
      }),
  )
}

/**
 * 远程批量移动（同机 SFTP rename，文件与目录均可）：
 * - 同名文件：询问覆盖/重命名/跳过（沿用传输冲突弹窗，支持批量统一）
 * - 同名目录：覆盖=递归合并（内部文件覆盖、子目录继续合并），重命名=自动加 (n)
 * - 禁止把目录移入其自身或子目录（防止循环）
 * @returns 实际完成移动的条目数（跳过/原位/用户取消不计）
 */
export async function move(sessionId: string, srcPaths: string[], targetDir: string): Promise<number> {
  const sftp = await getSftp(sessionId)
  let unify: ConflictAction | null = null
  let moved = 0
  for (const raw of srcPaths) {
    const src = raw.replace(/\/+$/, '')
    const name = basenameRemote(src)
    const dst = joinRemote(targetDir, name)
    if (src === dst) continue // 移动到原位置：无操作
    const srcIsDir = await remoteIsDir(sftp, src)
    if (srcIsDir && dst.startsWith(`${src}/`)) {
      throw new Error(`不能将文件夹「${name}」移动到它自身或其子文件夹中`)
    }
    if (!(await remoteExists(sftp, dst))) {
      await remoteRename(sftp, src, dst)
      moved++
      continue
    }
    const dstIsDir = await remoteIsDir(sftp, dst)
    let action: ConflictAction | null = unify
    if (!action) {
      const r = await askConflict('remote', name, targetDir, srcPaths.length > 1)
      if (r === 'cancel') return moved
      action = r.action
      if (r.applyAll) unify = action
    }
    if (action === 'skip') continue
    if (action === 'rename') {
      const nn = await uniqueRemoteName(sftp, targetDir, name)
      await remoteRename(sftp, src, joinRemote(targetDir, nn))
    } else if (srcIsDir && dstIsDir) {
      await mergeRemoteDir(sftp, src, dst)
    } else {
      await removeRemoteAny(sftp, dst, dstIsDir)
      await remoteRename(sftp, src, dst)
    }
    moved++
  }
  return moved
}

/** 目录合并移动：把 src 内条目逐个 rename 进 dst（文件覆盖、子目录递归合并），最后删空 src */
async function mergeRemoteDir(sftp: SFTPWrapper, src: string, dst: string): Promise<void> {
  const entries = await new Promise<{ filename: string }[]>((resolve, reject) => {
    sftp.readdir(src, (err, list) => (err ? reject(err) : resolve(list)))
  })
  for (const e of entries) {
    const childSrc = joinRemote(src, e.filename)
    const childDst = joinRemote(dst, e.filename)
    const srcDir = await remoteIsDir(sftp, childSrc)
    if (await remoteExists(sftp, childDst)) {
      const dstDir = await remoteIsDir(sftp, childDst)
      if (srcDir && dstDir) {
        await mergeRemoteDir(sftp, childSrc, childDst)
        continue
      }
      // 用户已选择整体覆盖：类型相同文件直接覆盖；类型不同（文件↔目录）先删目标
      await removeRemoteAny(sftp, childDst, dstDir)
    }
    await remoteRename(sftp, childSrc, childDst)
  }
  await new Promise<void>((resolve, reject) => {
    sftp.rmdir(src, err => (err ? reject(err) : resolve()))
  })
}

function remoteRename(sftp: SFTPWrapper, from: string, to: string): Promise<void> {
  return new Promise((resolve, reject) => {
    sftp.rename(from, to, err => (err ? reject(err) : resolve()))
  })
}

function remoteIsDir(sftp: SFTPWrapper, p: string): Promise<boolean> {
  return new Promise((resolve, reject) => {
    sftp.lstat(p, (err, st) => (err ? reject(err) : resolve(st.isDirectory())))
  })
}

async function removeRemoteAny(sftp: SFTPWrapper, p: string, isDir: boolean): Promise<void> {
  if (!isDir) {
    await new Promise<void>((resolve, reject) => {
      sftp.unlink(p, err => (err ? reject(err) : resolve()))
    })
    return
  }
  await rmRemoteDir(sftp, p)
}

/**
 * 远程批量添加执行权限：读取原权限后补上 u+x/g+x/o+x（不影响原有读写位）
 * @returns 实际设置成功的条目数
 */
export async function chmodExec(sessionId: string, paths: string[]): Promise<number> {
  const sftp = await getSftp(sessionId)
  let done = 0
  for (const p of paths) {
    const st = await new Promise<{ mode: number }>((resolve, reject) => {
      sftp.lstat(p, (err, s) => (err ? reject(err) : resolve(s)))
    })
    const mode = (st.mode & 0o7777) | 0o111
    await new Promise<void>((resolve, reject) => {
      sftp.chmod(p, mode, err => (err ? reject(err) : resolve()))
    })
    done++
  }
  return done
}

export function realpath(sessionId: string, p: string): Promise<string> {
  return getSftp(sessionId).then(
    sftp =>
      new Promise((resolve, reject) => {
        sftp.realpath(p, (err, abs) => (err ? reject(err) : resolve(abs)))
      }),
  )
}

export async function home(sessionId: string): Promise<string> {
  return realpath(sessionId, '.')
}

// ---------- 文件内容读写（文本编辑） ----------

/** 获取编辑器允许的最大文件大小（字节），从设置动态读取 */
function getEditorMaxBytes(): number {
  const mb = getAll().settings.terminal.editorMaxSizeMB
  return Math.max(1, Math.min(mb, 1024)) * 1024 * 1024
}

/** 判断字节是否可能是二进制（含 NUL 字节） */
function isBinaryBuf(buf: Buffer): boolean {
  const len = Math.min(buf.length, 8192)
  for (let i = 0; i < len; i++) if (buf[i] === 0) return true
  return false
}

/** 读取远程文件文本内容；过大或二进制时抛自定义错误 */
export function readFile(sessionId: string, remotePath: string): Promise<string> {
  return getSftp(sessionId).then(
    sftp =>
      new Promise((resolve, reject) => {
        sftp.stat(remotePath, (err, stats) => {
          if (err) return reject(err)
          const size = Number(stats.size ?? 0)
          const maxBytes = getEditorMaxBytes()
          const maxMB = maxBytes / 1024 / 1024
          if (size > maxBytes) {
            return reject(
              new Error(
                `文件过大（${(size / 1024 / 1024).toFixed(1)} MB），超过编辑器上限 ${maxMB} MB，请用其它方式编辑。`,
              ),
            )
          }
          sftp.readFile(remotePath, (e, data) => {
            if (e) return reject(e)
            if (isBinaryBuf(data)) {
              return reject(new Error('该文件为二进制文件，无法用文本编辑器打开。'))
            }
            resolve(data.toString('utf8'))
          })
        })
      }),
  )
}

/**
 * 写入文本到远程文件（覆盖）。
 * previousContent 为保存前的内容（由编辑器提供），写入成功后留存为历史版本；
 * 未提供时不记录历史（如 touch 新建/清空文件）。
 */
export async function writeFile(
  sessionId: string,
  remotePath: string,
  content: string,
  previousContent?: string,
): Promise<void> {
  const sftp = await getSftp(sessionId)
  await new Promise<void>((resolve, reject) => {
    sftp.writeFile(remotePath, Buffer.from(content, 'utf8'), err => (err ? reject(err) : resolve()))
  })
  if (previousContent === undefined || previousContent === content || !previousContent) return
  const session = getSession(sessionId)
  if (!session) return
  // 历史记录失败不影响保存主流程
  await recordSnapshot(session.info, remotePath, previousContent).catch(() => {})
}

/** 创建空文件（已存在则截断） */
export function touch(sessionId: string, remotePath: string): Promise<void> {
  return writeFile(sessionId, remotePath, '')
}

/** 根据扩展名生成远程解压命令（解压到同目录） */
function remoteExtractCmd(filePath: string): string | null {
  const lower = filePath.toLowerCase()
  const dir = filePath.replace(/\/[^/]+$/, '') || '.'
  const quoted = `'${filePath.replace(/'/g, "'\\''")}'`
  const quotedDir = `'${dir.replace(/'/g, "'\\''")}'`
  if (lower.endsWith('.tar.gz') || lower.endsWith('.tgz')) return `tar -xzf ${quoted} -C ${quotedDir}`
  if (lower.endsWith('.tar.bz2') || lower.endsWith('.tbz2')) return `tar -xjf ${quoted} -C ${quotedDir}`
  if (lower.endsWith('.tar.xz') || lower.endsWith('.txz')) return `tar -xJf ${quoted} -C ${quotedDir}`
  if (lower.endsWith('.tar')) return `tar -xf ${quoted} -C ${quotedDir}`
  if (lower.endsWith('.zip')) return `unzip -o ${quoted} -d ${quotedDir}`
  if (lower.endsWith('.7z')) return `7z x ${quoted} -o${quotedDir} -y`
  if (lower.endsWith('.gz')) return `gunzip -k -f ${quoted}`
  if (lower.endsWith('.bz2')) return `bunzip2 -k -f ${quoted}`
  if (lower.endsWith('.xz')) return `unxz -k -f ${quoted}`
  return null
}

/**
 * 远程解压：通过 SSH 执行解压命令（解压到文件所在目录）。
 * 返回命令的 stdout（成功时通常为空）。
 */
export async function extract(sessionId: string, remotePath: string): Promise<string> {
  const cmd = remoteExtractCmd(remotePath)
  if (!cmd) throw new Error(`不支持的压缩格式：${remotePath}`)
  // 一次执行同时拿到退出码与输出，避免同一命令重复执行
  // （对 gunzip 等有副作用的命令会导致二次解压失败）
  const res = await execCommand(sessionId, cmd)
  if (res.code !== 0) {
    throw new Error(res.stderr.trim() || res.stdout.trim() || `解压失败（退出码 ${res.code}）`)
  }
  return res.stdout
}

/** 检测远程是否安装 unzip（command -v 退出码 0 即视为可用） */
export async function hasUnzip(sessionId: string): Promise<boolean> {
  try {
    const r = await execCommand(sessionId, 'command -v unzip')
    return r.code === 0 && r.stdout.trim().length > 0
  } catch {
    return false
  }
}

/** 检测远程是否安装 tar（打包上传/下载依赖） */
export async function hasTar(sessionId: string): Promise<boolean> {
  try {
    const r = await execCommand(sessionId, 'command -v tar')
    return r.code === 0 && r.stdout.trim().length > 0
  } catch {
    return false
  }
}

/**
 * 生成流式安装依赖包的 shell 脚本：自动检测包管理器 + root 检测 + 调用安装命令，
 * 实时输出（stdout/stderr）通过 ssh:stream:data 广播给渲染进程，
 * 结束时通过 ssh:stream:close 推送退出码。
 */
function installPkgScript(pkg: 'unzip' | 'tar'): string {
  // 用 String.raw 避免 ${} 被 JS 模板字符串解析（脚本里都是 shell 变量）
  return String.raw`set -e
PM=
for c in apt-get yum dnf apk pacman zypper; do
  if command -v "$c" >/dev/null 2>&1; then PM="$c"; break; fi
done
if [ -z "$PM" ]; then
  echo "未检测到可用的包管理器，请手动安装 ${pkg}" >&2
  exit 2
fi
echo "使用包管理器: $PM"
if [ "$(id -u)" != "0" ]; then
  SUDO="sudo -n"
  echo "非 root 用户，使用 sudo -n（要求已配置免密 sudo）"
else
  SUDO=""
fi
case "$PM" in
  apt-get) $SUDO apt-get install -y ${pkg} ;;
  yum)     $SUDO yum install -y ${pkg} ;;
  dnf)     $SUDO dnf install -y ${pkg} ;;
  apk)     $SUDO apk add --no-cache ${pkg} ;;
  pacman)  $SUDO pacman -S --noconfirm ${pkg} ;;
  zypper)  $SUDO zypper install -y ${pkg} ;;
  *)       echo "不支持的包管理器: $PM" >&2; exit 3 ;;
esac`
}

/** 流式安装 unzip，返回 streamId */
export async function installUnzipStream(sessionId: string): Promise<string> {
  return execStream(sessionId, installPkgScript('unzip'))
}

/** 流式安装 tar，返回 streamId */
export async function installTarStream(sessionId: string): Promise<string> {
  return execStream(sessionId, installPkgScript('tar'))
}

/** 远程路径拼接（POSIX） */
function joinRemote(dir: string, name: string): string {
  const d = dir === '/' ? '' : dir.replace(/\/+$/, '')
  return `${d}/${name}`
}

/** 递归创建远程目录 */
async function ensureRemoteDir(sftp: SFTPWrapper, dir: string): Promise<void> {
  const parts = dir.split('/').filter(Boolean)
  let cur = dir.startsWith('/') ? '' : '.'
  for (const part of parts) {
    cur = cur === '' ? `/${part}` : cur === '.' ? part : `${cur}/${part}`
    const exists = await new Promise<boolean>(resolve => {
      sftp.lstat(cur, err => resolve(!err))
    })
    if (!exists) {
      await new Promise<void>((resolve, reject) => {
        sftp.mkdir(cur, err => (err ? reject(err) : resolve()))
      })
    }
  }
}

/** 远程条目是否存在 */
function remoteExists(sftp: SFTPWrapper, p: string): Promise<boolean> {
  return new Promise(resolve => {
    sftp.exists(p, exists => resolve(!!exists))
  })
}

// ---------- 传输队列 ----------

const transfers = new Map<string, TransferItem>()
/** 每会话串行执行队列 */
const queues = new Map<string, Promise<void>>()

/** 用户主动取消 */
class CancelledError extends Error {
  constructor() {
    super('已取消')
    this.name = 'CancelledError'
  }
}

/** 传输控制块：取消标志 + 中止入口 + 看门狗时间戳 */
interface TransferCtl {
  sessionId: string
  cancelled: boolean
  /** 最后一次分块完成的时间戳（无进展超时判定） */
  lastProgress: number
  /** 引擎运行中可调用：立即中断传输（取消/超时/连接断开） */
  abort: ((err: Error) => void) | null
}
const ctls = new Map<string, TransferCtl>()

function enqueue(sessionId: string, task: () => Promise<void>) {
  const prev = queues.get(sessionId) ?? Promise.resolve()
  const next = prev.catch(() => {}).then(task)
  next.catch(() => {}).finally(() => {
    if (queues.get(sessionId) === next) queues.delete(sessionId)
  })
  queues.set(sessionId, next)
}

function emitTransfer(item: TransferItem) {
  broadcast('transfer:progress', { ...item })
}

/**
 * 看门狗：连接静默断开时 SFTP 请求永远得不到响应（无错误也无进展），
 * 定期检查无进展的活动任务并中止，避免任务永久卡在"传输中"。
 */
const WATCHDOG_MS = 30_000
setInterval(() => {
  const now = Date.now()
  for (const ctl of ctls.values()) {
    if (ctl.abort && now - ctl.lastProgress > WATCHDOG_MS) {
      ctl.abort(new Error('传输无响应，连接可能已中断'))
    }
  }
}, 5000)

/** SSH 会话关闭时，立即中断该会话的所有传输任务 */
onSessionClosed(sessionId => {
  for (const ctl of ctls.values()) {
    if (ctl.sessionId === sessionId && ctl.abort) {
      ctl.abort(new Error('SSH 连接已断开，传输中断'))
    }
  }
})

/** 递归计算本地路径总大小（目录内所有文件之和） */
async function calcLocalTotalSize(p: string): Promise<number> {
  const st = await fsp.stat(p)
  if (!st.isDirectory()) return st.size
  let total = 0
  const children = await fsp.readdir(p)
  for (const child of children) {
    total += await calcLocalTotalSize(path.join(p, child))
  }
  return total
}

/** 递归计算远程路径总大小（目录内所有文件之和） */
async function calcRemoteTotalSize(sftp: SFTPWrapper, p: string): Promise<number> {
  const stats = await new Promise<Stats>((resolve, reject) => {
    sftp.lstat(p, (err, s) => (err ? reject(err) : resolve(s)))
  })
  if (!stats.isDirectory()) return Number(stats.size)
  const entries = await new Promise<{ filename: string }[]>((resolve, reject) => {
    sftp.readdir(p, (err, list) => (err ? reject(err) : resolve(list)))
  })
  let total = 0
  for (const e of entries) {
    total += await calcRemoteTotalSize(sftp, joinRemote(p, e.filename))
  }
  return total
}

function newCtl(sessionId: string): TransferCtl {
  return { sessionId, cancelled: false, lastProgress: Date.now(), abort: null }
}

/** 生成远程不冲突的名称：name.ext → name (1).ext 递增 */
async function uniqueRemoteName(sftp: SFTPWrapper, dir: string, name: string): Promise<string> {
  const dot = name.lastIndexOf('.')
  const base = dot > 0 ? name.slice(0, dot) : name
  const ext = dot > 0 ? name.slice(dot) : ''
  for (let i = 1; i < 1000; i++) {
    const candidate = `${base} (${i})${ext}`
    if (!(await remoteExists(sftp, joinRemote(dir, candidate)))) return candidate
  }
  return `${base} (${Date.now()})${ext}`
}

/** 上传冲突处理动作 */
type ConflictAction = 'overwrite' | 'rename' | 'skip'

/** 冲突询问结果：'cancel' 表示放弃整批传输 */
type ConflictResult = { action: ConflictAction; applyAll: boolean } | 'cancel'

/** 待渲染进程回复的冲突询问（token -> resolve） */
const pendingConflicts = new Map<string, (r: ConflictResult) => void>()

/** 渲染进程回复冲突询问（由 sftpIpc 转发调用） */
export function resolveConflict(token: string, result: ConflictResult): void {
  const resolve = pendingConflicts.get(token)
  if (resolve) {
    pendingConflicts.delete(token)
    resolve(result)
  }
}

/** 同名冲突询问：委托渲染进程弹出自定义 Modal（覆盖/重命名/跳过/取消） */
async function askConflict(target: 'remote' | 'local', name: string, dir: string, showCheckbox: boolean): Promise<ConflictResult> {
  const win = BrowserWindow.getAllWindows().find(w => !w.isDestroyed())
  if (!win) return 'cancel'
  const token = randomUUID()
  return new Promise<ConflictResult>(resolve => {
    pendingConflicts.set(token, resolve)
    win.webContents.send('sftp:conflict:request', { token, target, name, dir, showCheckbox })
  })
}

async function localExists(p: string): Promise<boolean> {
  try {
    await fsp.access(p)
    return true
  } catch {
    return false
  }
}

/** 生成本地不冲突的名称：name.ext → name (1).ext 递增 */
async function uniqueLocalName(dir: string, name: string): Promise<string> {
  const dot = name.lastIndexOf('.')
  const base = dot > 0 ? name.slice(0, dot) : name
  const ext = dot > 0 ? name.slice(dot) : ''
  for (let i = 1; i < 1000; i++) {
    const candidate = `${base} (${i})${ext}`
    if (!(await localExists(path.join(dir, candidate)))) return candidate
  }
  return `${base} (${Date.now()})${ext}`
}

/** 上传：支持文件与目录（递归），同一会话内串行执行；同名文件询问覆盖/重命名/跳过 */
export async function upload(sessionId: string, localPaths: string[], remoteDir: string): Promise<string[]> {
  const session = asSession(sessionId)
  if (!session) throw new Error('SSH 会话不存在或已断开')
  const sftp = await getSftp(sessionId)

  // ---------- 同名冲突处理 ----------
  let unify: ConflictAction | null = null
  const planned: { localPath: string; remoteName: string }[] = []

  for (const lp of localPaths) {
    const original = path.basename(lp)
    let remoteName = original
    if (await remoteExists(sftp, joinRemote(remoteDir, original))) {
      let action: ConflictAction | null = unify
      if (!action) {
        const r = await askConflict('remote', original, remoteDir, localPaths.length > 1)
        if (r === 'cancel') return [] // 用户取消整个上传
        action = r.action
        if (r.applyAll) unify = action
      }
      if (action === 'skip') continue
      if (action === 'rename') remoteName = await uniqueRemoteName(sftp, remoteDir, original)
    }
    planned.push({ localPath: lp, remoteName })
  }

  if (!planned.length) return []

  const ids: string[] = []
  for (const { localPath: lp, remoteName } of planned) {
    const id = randomUUID()
    const size = await calcLocalTotalSize(lp).catch(() => 0)
    transfers.set(id, {
      id,
      direction: 'upload',
      connectionId: session.connCfg.id,
      localPath: lp,
      remotePath: joinRemote(remoteDir, remoteName),
      name: remoteName,
      size,
      transferred: 0,
      status: 'pending',
      speed: 0,
    })
    ctls.set(id, newCtl(sessionId))
    ids.push(id)
    emitTransfer(transfers.get(id)!)
  }

  enqueue(sessionId, () => runQueue(sessionId, ids, 'upload'))
  return ids
}

/** 下载：支持文件与目录（递归），同一会话内串行执行；本地同名文件询问覆盖/重命名/跳过 */
export async function download(sessionId: string, remotePaths: string[], localDir: string): Promise<string[]> {
  const session = asSession(sessionId)
  if (!session) throw new Error('SSH 会话不存在或已断开')
  const sftp = await getSftp(sessionId)

  // ---------- 本地同名冲突处理 ----------
  let unify: ConflictAction | null = null
  const planned: { remotePath: string; localName: string }[] = []

  for (const rp of remotePaths) {
    const original = basenameRemote(rp)
    let localName = original
    if (await localExists(path.join(localDir, original))) {
      let action: ConflictAction | null = unify
      if (!action) {
        const r = await askConflict('local', original, localDir, remotePaths.length > 1)
        if (r === 'cancel') return [] // 用户取消整个下载
        action = r.action
        if (r.applyAll) unify = action
      }
      if (action === 'skip') continue
      if (action === 'rename') localName = await uniqueLocalName(localDir, original)
    }
    planned.push({ remotePath: rp, localName })
  }

  if (!planned.length) return []

  const ids: string[] = []
  for (const { remotePath: rp, localName } of planned) {
    const id = randomUUID()
    const size = await calcRemoteTotalSize(sftp, rp).catch(() => 0)
    transfers.set(id, {
      id,
      direction: 'download',
      connectionId: session.connCfg.id,
      localPath: path.join(localDir, localName),
      remotePath: rp,
      name: localName,
      size,
      transferred: 0,
      status: 'pending',
      speed: 0,
    })
    ctls.set(id, newCtl(sessionId))
    ids.push(id)
    emitTransfer(transfers.get(id)!)
  }

  enqueue(sessionId, () => runQueue(sessionId, ids, 'download'))
  return ids
}

/** 队列执行：逐个任务运行，取消/失败不影响后续任务 */
async function runQueue(sessionId: string, ids: string[], direction: 'upload' | 'download') {
  for (const id of ids) {
    const item = transfers.get(id)
    if (!item) continue
    const ctl = ctls.get(id)
    if (ctl?.cancelled) {
      if (item.status !== 'cancelled') {
        item.status = 'cancelled'
        item.speed = 0
        emitTransfer(item)
      }
      continue
    }
    const ctx = { baseTransferred: 0 }
    try {
      if (direction === 'upload') {
        await uploadEntry(sessionId, item, ctx, item.localPath, item.remotePath)
      } else {
        await downloadEntry(sessionId, item, ctx, item.remotePath, item.localPath)
      }
      item.transferred = item.size
      item.speed = 0
      item.status = 'done'
      emitTransfer(item)
    } catch (e) {
      item.speed = 0
      if (e instanceof CancelledError) {
        item.status = 'cancelled'
      } else {
        item.status = 'error'
        item.error = (e as Error).message
      }
      emitTransfer(item)
    } finally {
      ctls.delete(id)
      transfers.delete(id)
    }
  }
}

/** 取消传输：pending 立即标记取消；active 通知引擎中断（引擎回调后标记） */
export function cancelTransfer(id: string): boolean {
  const item = transfers.get(id)
  if (!item) return false
  if (item.status !== 'pending' && item.status !== 'active') return false
  const ctl = ctls.get(id)
  if (ctl) ctl.cancelled = true
  if (item.status === 'pending') {
    item.status = 'cancelled'
    item.speed = 0
    emitTransfer(item)
  } else if (ctl) {
    ctl.abort?.(new CancelledError())
  }
  return true
}

function basenameRemote(p: string): string {
  return p.replace(/\/+$/, '').split('/').pop() ?? p
}

// ---------- 可取消的管道式传输引擎 ----------

/** 单个 SFTP 读写请求的块大小（与 ssh2 fastXfer 默认一致） */
const CHUNK_SIZE = 32 * 1024
/** 并发请求数上限 */
const PIPELINE_MAX = 64

/**
 * 从设置读取传输并发数。部分服务器的 sftp-server 实现（NAS/嵌入式/Windows OpenSSH 等）
 * 无法承受高并发写，会崩溃导致整个 SSH 连接被重置（ECONNRESET），故默认保守值 4。
 */
function pipelineCount(): number {
  try {
    const c = getAll().settings.ssh.transferConcurrency
    if (Number.isFinite(c) && c >= 1) return Math.min(PIPELINE_MAX, Math.floor(c))
  } catch {
    // 配置读取失败时使用保守默认
  }
  return 4
}

/**
 * 传输限速器：按 KB/s 均匀放行数据块；未设置（0）时返回 null，不产生任何开销。
 * 多个传输任务各自持有独立限速器，限速值作用于单任务。
 */
function makeLimiter(): ((bytes: number) => Promise<void>) | null {
  let limitKBps = 0
  try {
    limitKBps = getAll().settings.ssh.transferSpeedLimitKBps || 0
  } catch {
    limitKBps = 0
  }
  if (!Number.isFinite(limitKBps) || limitKBps <= 0) return null
  const bytesPerMs = (limitKBps * 1024) / 1000
  let nextAt = Date.now()
  return async (bytes: number) => {
    const now = Date.now()
    const start = Math.max(now, nextAt)
    nextAt = start + bytes / bytesPerMs
    if (start > now) await new Promise(r => setTimeout(r, start - now))
  }
}

function sftpOpen(sftp: SFTPWrapper, p: string, flags: OpenMode): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    sftp.open(p, flags, (err, handle) => (err ? reject(err) : resolve(handle)))
  })
}

/**
 * 将外部 Promise 与传输中止信号竞争。
 * 中止（取消/看门狗超时/连接断开）可作用于引擎所有阶段，包括 open/lstat/readdir
 * 等在死连接上回调永不触发、且无法自行失败的 SFTP 操作。
 */
function withAbort<T>(p: Promise<T>, ctl: TransferCtl | undefined): Promise<T> {
  if (!ctl) return p
  return new Promise<T>((resolve, reject) => {
    const abortP = new Promise<never>((_, rej) => {
      ctl.abort = err => rej(err)
    })
    abortP.catch(() => {})
    let settled = false
    const done = (fn: () => void) => {
      if (settled) return
      settled = true
      fn()
    }
    p.then(v => done(() => resolve(v)), e => done(() => reject(e)))
    abortP.then(() => {}, e => done(() => reject(e)))
  })
}

function sftpClose(sftp: SFTPWrapper, handle: Buffer): void {
  sftp.close(handle, () => {})
}

async function uploadEntry(
  sessionId: string,
  item: TransferItem,
  ctx: { baseTransferred: number },
  localPath: string,
  remotePath: string,
) {
  const sftp = await getSftp(sessionId)
  const st = await fsp.stat(localPath)

  if (st.isDirectory()) {
    const ctl = ctls.get(item.id)
    if (ctl?.cancelled) throw new CancelledError()
    if (ctl) ctl.lastProgress = Date.now()
    await withAbort(ensureRemoteDir(sftp, remotePath), ctl)
    const children = await fsp.readdir(localPath)
    for (const child of children) {
      await uploadEntry(sessionId, item, ctx, path.join(localPath, child), joinRemote(remotePath, child))
    }
    return
  }

  item.status = 'active'
  emitTransfer(item)

  const ctl = ctls.get(item.id)
  if (ctl?.cancelled) throw new CancelledError()
  if (ctl) ctl.lastProgress = Date.now()

  let lastTs = Date.now()
  let lastBytes = 0
  await putFile(sftp, localPath, remotePath, st.size, ctl, sent => {
    item.transferred = ctx.baseTransferred + sent
    const now = Date.now()
    if (now - lastTs > 300) {
      const instant = ((sent - lastBytes) * 1000) / (now - lastTs)
      item.speed = item.speed > 0 ? item.speed * 0.6 + instant * 0.4 : instant
      lastTs = now
      lastBytes = sent
      emitTransfer(item)
    }
  })

  ctx.baseTransferred += st.size
  item.transferred = ctx.baseTransferred
}

/**
 * 管道式上传：本地分块读取 + 并发 SFTP write。
 * 相比 fastPut 增加取消支持、进度回调与超时中止能力。
 */
async function putFile(
  sftp: SFTPWrapper,
  localPath: string,
  remotePath: string,
  fileSize: number,
  ctl: TransferCtl | undefined,
  onProgress: (sent: number) => void,
): Promise<void> {
  // 排队等待期间不计入看门狗，开始传输时重置
  if (ctl) ctl.lastProgress = Date.now()
  const limiter = makeLimiter()

  // 断点续传：远程已存在同名文件且小于源文件时，从已有大小处继续写入
  const existing = await withAbort(
    new Promise<number>(resolve => {
      sftp.stat(remotePath, (err, st) => resolve(err ? 0 : Number(st.size ?? 0)))
    }),
    ctl,
  )
  if (existing > 0 && existing === fileSize) {
    onProgress(fileSize)
    return
  }
  const resume = existing > 0 && existing < fileSize ? existing : 0
  const handle = await withAbort(sftpOpen(sftp, remotePath, resume > 0 ? 'r+' : 'w'), ctl)
  const fd = await fsp.open(localPath, 'r')
  try {
    await new Promise<void>((resolve, reject) => {
      let offset = resume
      let inFlight = 0
      let settled = false
      const fail = (err: Error) => {
        if (settled) return
        settled = true
        reject(err)
      }
      if (ctl) ctl.abort = fail
      if (resume > 0) onProgress(resume)
      const pump = async () => {
        if (settled) return
        if (ctl?.cancelled) return fail(new CancelledError())
        if (offset >= fileSize) {
          if (inFlight === 0) {
            settled = true
            resolve()
          }
          return
        }
        const pos = offset
        const len = Math.min(CHUNK_SIZE, fileSize - offset)
        offset += len
        inFlight++
        const buf = Buffer.allocUnsafe(len)
        try {
          await fd.read(buf, 0, len, pos)
          if (settled) return
          if (limiter) await limiter(len)
          if (settled) return
          sftp.write(handle, buf, 0, len, pos, err => {
            inFlight--
            if (settled) return
            if (err) return fail(err instanceof Error ? err : new Error(String(err)))
            if (ctl) ctl.lastProgress = Date.now()
            onProgress(pos + len)
            void pump()
          })
        } catch (err) {
          inFlight--
          fail(err instanceof Error ? err : new Error(String(err)))
        }
      }
      for (let i = 0, n = pipelineCount(); i < n; i++) void pump()
    })
  } finally {
    if (ctl) ctl.abort = null
    sftpClose(sftp, handle)
    await fd.close().catch(() => {})
  }
}

async function downloadEntry(
  sessionId: string,
  item: TransferItem,
  ctx: { baseTransferred: number },
  remotePath: string,
  localPath: string,
) {
  const sftp = await getSftp(sessionId)
  const ctl0 = ctls.get(item.id)
  if (ctl0?.cancelled) throw new CancelledError()
  if (ctl0) ctl0.lastProgress = Date.now()
  const stats = await withAbort(
    new Promise<Stats>((resolve, reject) => {
      sftp.lstat(remotePath, (err, s) => (err ? reject(err) : resolve(s)))
    }),
    ctl0,
  )

  if (stats.isDirectory()) {
    await fsp.mkdir(localPath, { recursive: true })
    const entries = await withAbort(
      new Promise<{ filename: string }[]>((resolve, reject) => {
        sftp.readdir(remotePath, (err, list) => (err ? reject(err) : resolve(list)))
      }),
      ctl0,
    )
    for (const e of entries) {
      await downloadEntry(
        sessionId,
        item,
        ctx,
        joinRemote(remotePath, e.filename),
        path.join(localPath, e.filename),
      )
    }
    return
  }

  item.status = 'active'
  emitTransfer(item)

  const fileSize = Number(stats.size)
  const ctl = ctl0
  if (ctl?.cancelled) throw new CancelledError()
  if (ctl) ctl.lastProgress = Date.now()

  let lastTs = Date.now()
  let lastBytes = 0
  await getFile(sftp, remotePath, localPath, fileSize, ctl, sent => {
    item.transferred = ctx.baseTransferred + sent
    const now = Date.now()
    if (now - lastTs > 300) {
      const instant = ((sent - lastBytes) * 1000) / (now - lastTs)
      item.speed = item.speed > 0 ? item.speed * 0.6 + instant * 0.4 : instant
      lastTs = now
      lastBytes = sent
      emitTransfer(item)
    }
  })

  ctx.baseTransferred += fileSize
  item.transferred = ctx.baseTransferred
}

/** 管道式下载：并发 SFTP read + 本地按偏移写入 */
async function getFile(
  sftp: SFTPWrapper,
  remotePath: string,
  localPath: string,
  fileSize: number,
  ctl: TransferCtl | undefined,
  onProgress: (received: number) => void,
): Promise<void> {
  // 排队等待期间不计入看门狗，开始传输时重置
  if (ctl) ctl.lastProgress = Date.now()
  const limiter = makeLimiter()

  // 断点续传：本地已有同名文件且小于远程文件时，从已有大小处继续写入
  const existing = await fsp
    .stat(localPath)
    .then(s => s.size)
    .catch(() => 0)
  if (existing > 0 && existing === fileSize) {
    onProgress(fileSize)
    return
  }
  const resume = existing > 0 && existing < fileSize ? existing : 0
  const handle = await withAbort(sftpOpen(sftp, remotePath, 'r'), ctl)
  const fd = await fsp.open(localPath, resume > 0 ? 'r+' : 'w')
  try {
    await new Promise<void>((resolve, reject) => {
      let offset = resume
      let inFlight = 0
      let settled = false
      const fail = (err: Error) => {
        if (settled) return
        settled = true
        reject(err)
      }
      if (ctl) ctl.abort = fail
      if (resume > 0) onProgress(resume)
      const pump = async () => {
        if (settled) return
        if (ctl?.cancelled) return fail(new CancelledError())
        if (offset >= fileSize) {
          if (inFlight === 0) {
            settled = true
            resolve()
          }
          return
        }
        const pos = offset
        const len = Math.min(CHUNK_SIZE, fileSize - offset)
        offset += len
        inFlight++
        const buf = Buffer.allocUnsafe(len)
        try {
          if (limiter) await limiter(len)
          if (settled) return
          sftp.read(handle, buf, 0, len, pos, (err, bytesRead) => {
            inFlight--
            if (settled) return
            if (err) return fail(err instanceof Error ? err : new Error(String(err)))
            fd.write(buf, 0, bytesRead, pos)
              .then(() => {
                if (settled) return
                if (ctl) ctl.lastProgress = Date.now()
                onProgress(pos + bytesRead)
                void pump()
              })
              .catch((werr: Error) => fail(werr))
          })
        } catch (err) {
          inFlight--
          fail(err instanceof Error ? err : new Error(String(err)))
        }
      }
      for (let i = 0, n = pipelineCount(); i < n; i++) void pump()
    })
  } finally {
    if (ctl) ctl.abort = null
    sftpClose(sftp, handle)
    await fd.close().catch(() => {})
  }
}

// ---------- 打包压缩传输 ----------

/** 传输显示用时间戳 */
function stampName(): string {
  return new Date()
    .toISOString()
    .replace(/[-:]/g, '')
    .replace('T', '-')
    .slice(0, 15)
}

/**
 * 打包上传：本地 tar.gz → 上传到远程临时文件 → 远程解压到目标目录并清理。
 * 适用于大量小文件/深层目录，避免逐文件往返开销。返回传输任务 id。
 */
export async function uploadPack(
  sessionId: string,
  localPaths: string[],
  remoteDir: string,
): Promise<string> {
  const session = asSession(sessionId)
  if (!session) throw new Error('SSH 会话不存在或已断开')
  if (!localPaths.length) throw new Error('没有需要上传的文件')

  const id = randomUUID()
  const archive = path.join(os.tmpdir(), `mssh-pack-${id}.tar.gz`)
  // 逐个路径用 -C 指定父目录，兼容 GNU tar 与 Windows 自带 bsdtar
  const args = ['-czf', archive]
  for (const p of localPaths) args.push('-C', path.dirname(p), path.basename(p))
  await execFileAsync('tar', args, { maxBuffer: 1024 * 1024 })
  const st = await fsp.stat(archive)
  if (st.size <= 0) {
    await fsp.rm(archive, { force: true })
    throw new Error('打包失败：生成的文件为空')
  }

  const remoteTmp = joinRemote(remoteDir, `.mssh-pack-${id}.tar.gz`)
  const packName = `pack-${stampName()}.tar.gz`
  const item: TransferItem = {
    id,
    direction: 'upload',
    connectionId: session.connCfg.id,
    localPath: archive,
    remotePath: joinRemote(remoteDir, packName),
    name: packName,
    size: st.size,
    transferred: 0,
    status: 'pending',
    speed: 0,
  }
  const ctl = newCtl(sessionId)
  transfers.set(id, item)
  ctls.set(id, ctl)
  emitTransfer(item)

  enqueue(sessionId, async () => {
    try {
      if (ctl.cancelled) {
        item.status = 'cancelled'
        emitTransfer(item)
        return
      }
      const sftp = await getSftp(sessionId)
      item.status = 'active'
      emitTransfer(item)
      let lastTs = Date.now()
      let lastBytes = 0
      await putFile(sftp, archive, remoteTmp, st.size, ctl, sent => {
        item.transferred = sent
        const now = Date.now()
        if (now - lastTs > 300) {
          const instant = ((sent - lastBytes) * 1000) / (now - lastTs)
          item.speed = item.speed > 0 ? item.speed * 0.6 + instant * 0.4 : instant
          lastTs = now
          lastBytes = sent
          emitTransfer(item)
        }
      })
      if (ctl.cancelled) throw new CancelledError()
      ctl.lastProgress = Date.now()
      const res = await execCommand(
        sessionId,
        `mkdir -p ${sq(remoteDir)} && tar -xzf ${sq(remoteTmp)} -C ${sq(remoteDir)} && rm -f ${sq(remoteTmp)}`,
      )
      if (res.code !== 0) {
        throw new Error((res.stderr || res.stdout).trim() || `解压失败（退出码 ${res.code}）`)
      }
      item.transferred = st.size
      item.speed = 0
      item.status = 'done'
      emitTransfer(item)
    } catch (e) {
      item.speed = 0
      item.status = e instanceof CancelledError ? 'cancelled' : 'error'
      if (item.status === 'error') item.error = (e as Error).message
      emitTransfer(item)
    } finally {
      ctls.delete(id)
      transfers.delete(id)
      await fsp.rm(archive, { force: true }).catch(() => {})
    }
  })

  return id
}

/**
 * 打包下载：远程 tar.gz 到临时文件 → 下载到本地目录。
 * 目录/多文件一次压缩，最终得到压缩包；返回传输任务 id 列表（取消/跳过时为空）。
 */
export async function downloadPack(
  sessionId: string,
  remotePaths: string[],
  localDir: string,
): Promise<string[]> {
  const session = asSession(sessionId)
  if (!session) throw new Error('SSH 会话不存在或已断开')
  if (!remotePaths.length) return []

  const id = randomUUID()
  const baseName = `pack-${stampName()}.tar.gz`
  let localName = baseName
  if (await localExists(path.join(localDir, baseName))) {
    const r = await askConflict('local', baseName, localDir, false)
    if (r === 'cancel' || r.action === 'skip') return []
    if (r.action === 'rename') localName = await uniqueLocalName(localDir, baseName)
  }
  const localPath = path.join(localDir, localName)

  const remoteTmp = `/tmp/mssh-pack-${id}.tar.gz`
  // 面板一次只会选中同一目录下的条目，统一用首个路径的父目录
  const srcDir = remoteDirname(remotePaths[0])
  const names = remotePaths.map(p => sq(basenameRemote(p))).join(' ')
  const res = await execCommand(sessionId, `tar -czf ${sq(remoteTmp)} -C ${sq(srcDir)} ${names}`)
  if (res.code !== 0) {
    throw new Error((res.stderr || res.stdout).trim() || `打包失败（退出码 ${res.code}）`)
  }

  const sftp = await getSftp(sessionId)
  const stats = await new Promise<Stats>((resolve, reject) => {
    sftp.stat(remoteTmp, (err, s) => (err ? reject(err) : resolve(s)))
  })
  const size = Number(stats.size ?? 0)

  // 覆盖下载时清空旧文件，避免断点续传把旧内容拼进新压缩包
  await fsp.rm(localPath, { force: true }).catch(() => {})

  const item: TransferItem = {
    id,
    direction: 'download',
    connectionId: session.connCfg.id,
    localPath,
    remotePath: remoteTmp,
    name: localName,
    size,
    transferred: 0,
    status: 'pending',
    speed: 0,
  }
  const ctl = newCtl(sessionId)
  transfers.set(id, item)
  ctls.set(id, ctl)
  emitTransfer(item)

  enqueue(sessionId, async () => {
    try {
      if (ctl.cancelled) {
        item.status = 'cancelled'
        emitTransfer(item)
        return
      }
      item.status = 'active'
      emitTransfer(item)
      let lastTs = Date.now()
      let lastBytes = 0
      await getFile(sftp, remoteTmp, localPath, size, ctl, sent => {
        item.transferred = sent
        const now = Date.now()
        if (now - lastTs > 300) {
          const instant = ((sent - lastBytes) * 1000) / (now - lastTs)
          item.speed = item.speed > 0 ? item.speed * 0.6 + instant * 0.4 : instant
          lastTs = now
          lastBytes = sent
          emitTransfer(item)
        }
      })
      item.transferred = size
      item.speed = 0
      item.status = 'done'
      emitTransfer(item)
    } catch (e) {
      item.speed = 0
      item.status = e instanceof CancelledError ? 'cancelled' : 'error'
      if (item.status === 'error') item.error = (e as Error).message
      emitTransfer(item)
    } finally {
      ctls.delete(id)
      transfers.delete(id)
      await execCommand(sessionId, `rm -f ${sq(remoteTmp)}`).catch(() => {})
    }
  })

  return [id]
}

export { remoteExists }
