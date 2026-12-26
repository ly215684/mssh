# Changelog

本文件记录各版本的变更；发版时由 `scripts/release.mjs` 自动写入。

## [0.0.51] - 2026-12-12

### 重构
- 主进程由 Electron 30 迁移到 Go 1.27 + MyGo，移除 Node/Electron 运行时，改用系统 WebView 渲染
- SSH / Telnet / VNC、SFTP 双栏与传输队列（断点续传 / 限速 / 冲突询问 / 打包传输）、远程编辑与历史版本、Docker / Cron / 监控 / 系统管理、AI 对话与代理模式（内置 MCP 与交互式会话）、配置同步（本地文件 / WebDAV）全功能对齐 0.0.50
- 保留 `window.api` 门面与 `~/.ssh-hub/` 数据目录，旧 `enc:` 凭据尽力解密并重写为新格式
- 发布链路切换为 `mygo build` + 签名增量更新

### 注意
- 更新通道与 Electron 版不兼容：从 0.0.50 升级需手动安装一次 0.0.51，之后可自动更新
- `x/crypto/ssh` 不支持 zlib 压缩，设置中的「压缩传输」暂不生效

## [0.0.52] - 2026-12-13

- style: 为输入框添加outline样式并修正CSS变量引用 (defd675)

**完整变更**: git@ly_github:ly215684/mssh/compare/v0.0.51...v0.0.52

## [0.0.53] - 2026-12-13

- style: 将 mono 替换为 font-mono 并优化输入框交互样式 (db88b55)

**完整变更**: git@ly_github:ly215684/mssh/compare/v0.0.52...v0.0.53

## [0.0.54] - 2026-12-19

- feat: 新增多主题系统并迁移主题切换至设置页 (4e42d62)

**完整变更**: git@ly_github:ly215684/mssh/compare/v0.0.53...v0.0.54

## [0.0.55] - 2026-12-25

- build: 升级 mygo 相关依赖到 beta.14 并新增 cloudflare/circl 依赖 (7122438)

**完整变更**: git@ly_github:ly215684/mssh/compare/v0.0.54...v0.0.55

## [0.0.56] - 2026-12-26

- feat: 重构连接页结构，新增终端关键词高亮功能 (61a83cb)

**完整变更**: git@ly_github:ly215684/mssh/compare/v0.0.55...v0.0.56

