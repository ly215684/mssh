#!/usr/bin/env node
/**
 * 发布脚本：更新版本号 → 写 CHANGELOG 版本段 → 提交 → 打 tag → 推送远端
 *
 * 用法：
 *   pnpm release            # patch +1 (0.0.x)
 *   pnpm release minor      # minor +1 (0.x.0)
 *   pnpm release major      # major +1 (x.0.0)
 *   pnpm release 1.2.3      # 指定版本号
 *
 * mygo build 会把 CHANGELOG.md 中对应版本的段落作为更新说明，因此这里必须
 * 在打 tag 之前写入该版本段；推送 v* tag 后 CI 三平台签名构建并上传草稿 Release。
 */
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import { execSync } from 'node:child_process'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const pkgPath = path.join(root, 'package.json')
const changelogPath = path.join(root, 'CHANGELOG.md')

const die = msg => {
  console.error(`[release] ${msg}`)
  process.exit(1)
}

const run = (cmd, opts = {}) => {
  try {
    return execSync(cmd, { cwd: root, stdio: 'pipe', encoding: 'utf-8', ...opts })
  } catch (e) {
    // git 可能将失败原因写到 stdout 或 stderr，两者都要展示
    const detail = [e.stdout, e.stderr].map(s => (s || '').toString().trim()).filter(Boolean).join('\n')
    die(`命令执行失败: ${cmd}\n${detail || e.message}`)
  }
}

const canRun = cmd => {
  try {
    execSync(cmd, { cwd: root, stdio: 'pipe' })
    return true
  } catch {
    return false
  }
}

// ---------- git 环境预检查 ----------
if (!canRun('git rev-parse --git-dir')) {
  die('当前目录不是 git 仓库。请先执行:\n  git init && git remote add origin <仓库地址>')
}
if (!canRun('git remote get-url origin')) {
  die('尚未配置远端 origin。请先执行:\n  git remote add origin <仓库地址>')
}

// ---------- 参数解析 ----------
const arg = process.argv[2] ?? 'patch'
const bump = (version, type) => {
  const parts = version.replace(/^v/, '').split('.').map(Number)
  if (parts.length !== 3 || parts.some(Number.isNaN)) return null
  if (type === 'major') return `${parts[0] + 1}.0.0`
  if (type === 'minor') return `${parts[0]}.${parts[1] + 1}.0`
  if (type === 'patch') return `${parts[0]}.${parts[1]}.${parts[2] + 1}`
  return type.replace(/^v/, '')
}

// ---------- 预检查 ----------
const dirty = run('git status --porcelain')
if (dirty) die('工作区存在未提交的更改，请先提交或暂存：\n' + dirty)

const branch = run('git rev-parse --abbrev-ref HEAD').trim()

const pkg = JSON.parse(readFileSync(pkgPath, 'utf-8'))
const next = bump(pkg.version, arg)
if (!next || !/^\d+\.\d+\.\d+$/.test(next)) die(`无效的版本参数: "${arg}"（可用 patch/minor/major 或 x.y.z）`)

const tag = `v${next}`
if (run(`git tag -l ${tag}`)) die(`标签 ${tag} 已存在，请换一个版本号`)

// ---------- 生成 CHANGELOG 版本段（上个 tag 以来的提交） ----------
const prevTag = canRun('git describe --tags --abbrev=0')
  ? run('git describe --tags --abbrev=0').trim()
  : null
const range = prevTag ? `${prevTag}..HEAD` : 'HEAD'
const commits = run(`git log --no-merges --pretty=format:"- %s (%h)" ${range}`).trim()
const today = new Date().toISOString().slice(0, 10)
const remoteUrl = run('git remote get-url origin').trim()
const repoUrl = remoteUrl
  .replace(/^git@github\.com:/, 'https://github.com/')
  .replace(/\.git$/, '')
const compare = prevTag ? `\n\n**完整变更**: ${repoUrl}/compare/${prevTag}...${tag}\n` : '\n'

const section =
  `## [${next}] - ${today}\n\n` +
  (commits || '- 常规更新与问题修复') +
  compare

const header = '# Changelog\n\n本文件记录各版本的变更；发版时由 `scripts/release.mjs` 自动写入。\n\n'
const existing = existsSync(changelogPath) ? readFileSync(changelogPath, 'utf-8') : header
const body = existing.startsWith('# Changelog') ? existing : header + existing
const sep = body.endsWith('\n\n') ? '' : body.endsWith('\n') ? '\n' : '\n\n'
const updated = body + sep + section + '\n'
writeFileSync(changelogPath, updated, 'utf-8')

// mygo build 依赖该版本段生成更新说明，写入后立即校验
if (!readFileSync(changelogPath, 'utf-8').includes(`## [${next}]`)) {
  die('CHANGELOG.md 写入失败（版本段缺失）')
}
console.log(`[release] CHANGELOG 已写入 ${next}（${prevTag ? `${prevTag} 以来` : '全部提交'}）:\n${commits || '(无)'}`)

// ---------- 更新版本号 ----------
pkg.version = next
writeFileSync(pkgPath, JSON.stringify(pkg, null, 2) + '\n', 'utf-8')
// 校验写入未被外部程序（如 IDE 编辑器缓冲区）覆盖回去
if (!readFileSync(pkgPath, 'utf-8').includes(`"version": "${next}"`)) {
  die(`package.json 写入后被外部程序覆盖回旧值（IDE 中打开的 package.json 缓冲区可能已回写）。\n请关闭编辑器中的 package.json 标签页后重试。`)
}
console.log(`[release] ${pkg.version} -> ${next}  (branch: ${branch})`)

// ---------- 提交 + 打 tag + 推送 ----------
try {
  run(`git add package.json CHANGELOG.md`)
  // 暂存区无变化 = 文件在 add 前被外部还原，明确报错而非让 commit 含糊失败
  if (!run('git diff --cached --name-only')) {
    die('版本号 / CHANGELOG 修改未能进入暂存区（文件被外部程序还原）。请关闭编辑器中的相关标签页后重试。')
  }
  run(`git commit -m "chore(release): ${tag}"`)
  run(`git tag -a ${tag} -m "Release ${tag}"`)
  run(`git push origin ${branch} ${tag}`)
} catch (e) {
  die(`git 操作失败：${e.message}\n可手动回滚版本号后重试`)
}

console.log(`[release] 已推送 ${branch} 与标签 ${tag}，GitHub Actions 将三平台签名构建并上传草稿 Release`)
console.log(`[release] 查看进度: gh run watch 或仓库 Actions 页面`)