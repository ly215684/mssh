/** POSIX 路径处理：供终端 cwd 跟踪与 SFTP 远程路径同步使用 */

/** 规范化绝对路径：折叠重复斜杠、`.` 与 `..` */
export function normalizePosixPath(input: string): string {
  const stack: string[] = []
  for (const part of input.split('/')) {
    if (!part || part === '.') continue
    if (part === '..') stack.pop()
    else stack.push(part)
  }
  return '/' + stack.join('/')
}

/** 取第一段命令：按 && || ; | 切分，忽略引号内的分隔符 */
function firstCommand(line: string): string {
  let quote = ''
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]
    if (quote) {
      if (ch === quote) quote = ''
      continue
    }
    if (ch === '"' || ch === "'") {
      quote = ch
      continue
    }
    if (ch === ';' || ch === '|' || ch === '&') return line.slice(0, i)
  }
  return line
}

/** 去掉包裹的成对引号 */
function stripQuotes(arg: string): string {
  const first = arg[0]
  if ((first === '"' || first === "'") && arg.endsWith(first)) return arg.slice(1, -1)
  return arg
}

/**
 * 解析终端里输入的一行命令，若为 cd 则返回目标绝对路径。
 * 支持 cd / cd ~ / cd ~/x / cd .. / cd -（无法判断时返回 null）。
 */
export function applyCdCommand(
  line: string,
  currentDir: string,
  homeDir: string,
): string | null {
  let segment = firstCommand(line).trim()
  if (!segment) return null
  // 去掉行尾注释
  const hash = segment.indexOf(' #')
  if (hash > 0) segment = segment.slice(0, hash).trim()

  const m = /^(?:sudo\s+)?cd(?:\s+(.*))?$/.exec(segment)
  if (!m) return null

  const arg = stripQuotes((m[1] ?? '').trim())
  if (!arg) return homeDir ? normalizePosixPath(homeDir) : null
  // `cd -` 与含变量展开的路径无法静态判断
  if (arg === '-' || arg.includes('$')) return null
  if (arg === '~') return homeDir ? normalizePosixPath(homeDir) : null
  if (arg.startsWith('~/')) return homeDir ? normalizePosixPath(homeDir + arg.slice(1)) : null
  // `~user/...` 不支持
  if (arg.startsWith('~')) return null
  if (arg.startsWith('/')) return normalizePosixPath(arg)
  if (!currentDir) return null
  return normalizePosixPath(`${currentDir}/${arg}`)
}