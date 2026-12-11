import { createHash, randomBytes } from 'node:crypto'
import fsp from 'node:fs/promises'
import path from 'node:path'
import type { EditHistoryEntry, SshSessionInfo } from '../shared/types'
import { DATA_DIR } from './configStore'

/** 历史版本存储根目录（仅本机，不参与 WebDAV 同步） */
const HISTORY_ROOT = path.join(DATA_DIR, 'edit-history')
/** 每个远程路径最多保留的版本数 */
const MAX_VERSIONS = 30
/** 版本 id 格式：时间戳-8 位 hex，用于读取时校验，避免路径穿越 */
const ENTRY_ID_RE = /^\d{13}-[0-9a-f]{8}$/

interface StoredEntry extends EditHistoryEntry {
  /** 内容 sha256，用于跳过与上一版本相同的快照 */
  sha256: string
}

interface HistoryMeta {
  version: 1
  host: string
  port: number
  username: string
  path: string
  /** 新 → 旧 */
  entries: StoredEntry[]
}

function hash(value: string, len: number) {
  return createHash('sha256').update(value).digest('hex').slice(0, len)
}

/** 主机标识：同一服务器的不同连接共享历史 */
function serverKey(info: SshSessionInfo) {
  return hash(`${info.username}@${info.host}:${info.port}`, 16)
}

/** 远程绝对路径对应的历史目录 */
function fileDir(info: SshSessionInfo, remotePath: string) {
  return path.join(HISTORY_ROOT, serverKey(info), hash(remotePath, 20))
}

async function readMeta(dir: string): Promise<HistoryMeta | null> {
  try {
    const raw = await fsp.readFile(path.join(dir, 'meta.json'), 'utf8')
    const meta = JSON.parse(raw) as HistoryMeta
    if (meta?.version !== 1 || !Array.isArray(meta.entries)) return null
    return meta
  } catch {
    return null
  }
}

async function writeMeta(dir: string, meta: HistoryMeta) {
  await fsp.mkdir(dir, { recursive: true })
  await fsp.writeFile(path.join(dir, 'meta.json'), JSON.stringify(meta, null, 2), 'utf8')
}

/** 记录一次保存前的文件内容（空内容或与上一版本相同则跳过） */
export async function recordSnapshot(
  info: SshSessionInfo,
  remotePath: string,
  content: string,
): Promise<void> {
  if (!remotePath || !content) return
  const sha256 = createHash('sha256').update(content, 'utf8').digest('hex')
  const dir = fileDir(info, remotePath)
  const meta: HistoryMeta = (await readMeta(dir)) ?? {
    version: 1,
    host: info.host,
    port: info.port,
    username: info.username,
    path: remotePath,
    entries: [],
  }
  if (meta.entries[0]?.sha256 === sha256) return

  const id = `${Date.now()}-${randomBytes(4).toString('hex')}`
  await fsp.mkdir(dir, { recursive: true })
  await fsp.writeFile(path.join(dir, `${id}.txt`), content, 'utf8')
  meta.host = info.host
  meta.port = info.port
  meta.username = info.username
  meta.path = remotePath
  meta.entries.unshift({
    id,
    savedAt: Date.now(),
    size: Buffer.byteLength(content, 'utf8'),
    sha256,
  })

  // 超出上限的旧版本连同文件一起删除
  for (const old of meta.entries.splice(MAX_VERSIONS)) {
    await fsp.rm(path.join(dir, `${old.id}.txt`), { force: true })
  }
  await writeMeta(dir, meta)
}

/** 列出某远程文件的历史版本（新 → 旧） */
export async function listSnapshots(
  info: SshSessionInfo,
  remotePath: string,
): Promise<EditHistoryEntry[]> {
  const meta = await readMeta(fileDir(info, remotePath))
  return (meta?.entries ?? []).map(({ id, savedAt, size }) => ({ id, savedAt, size }))
}

/** 读取指定历史版本的内容 */
export async function readSnapshot(
  info: SshSessionInfo,
  remotePath: string,
  entryId: string,
): Promise<string> {
  if (!ENTRY_ID_RE.test(entryId)) throw new Error('无效的历史版本 id')
  const dir = fileDir(info, remotePath)
  const meta = await readMeta(dir)
  if (!meta?.entries.some(e => e.id === entryId)) {
    throw new Error('历史版本不存在或已被清理')
  }
  return fsp.readFile(path.join(dir, `${entryId}.txt`), 'utf8')
}

/** 清空某远程文件的全部历史版本 */
export async function clearSnapshots(info: SshSessionInfo, remotePath: string): Promise<void> {
  await fsp.rm(fileDir(info, remotePath), { recursive: true, force: true })
}