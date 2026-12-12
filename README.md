# VSGO

[![CI](https://github.com/wurenrumian/vsgo/actions/workflows/ci.yml/badge.svg)](https://github.com/wurenrumian/vsgo/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/wurenrumian/vsgo)](https://github.com/wurenrumian/vsgo/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

> A fast native code editor in Go (MyGo) — local + SSH remote workspaces, LSP, and Git. No Electron. No terminal. Just editing.

VSGO 是用 Go + [MyGo](https://github.com/egoist/mygo) 构建的原生（非 Electron）代码编辑器，
界面与操作遵循经典 VS Code 的布局和习惯：活动栏（资源管理器 / 搜索 / 源代码管理）、
编辑器标签页、状态栏、命令面板与完整的快捷键体系。它的定位不是全家桶 IDE，而是一台
轻量、安静、打开就能干活的日常编辑器——刻意不做内置终端，这是产品决策，不是缺漏。

![VSGO 界面（源代码管理视图）](assets/screenshot.png)

## 特性

- **本地 + SSH 远程工作区**：打开本地目录，或通过 SSH 连接远程主机——文件走 SFTP，
  Git、搜索与语言服务器运行在远端主机上，本地只负责编辑与渲染。连接面板支持从
  `~/.ssh/config` 一键导入主机点选、主机密钥指纹确认、远程目录浏览、断线横幅与
  免密重连、Close Remote；远程会话标识在状态栏常驻，不会被 LSP 状态覆盖。
- **LSP 语言智能**：每种语言按「最成熟且最快」原则选服务器并带回退链（Go 的 gopls、
  Python 的 ty、TypeScript 的 vtsls、C/C++ 的 clangd、C# 的 Roslyn、Java 的 jdtls），
  支持诊断、悬停、补全（增量同步）、跳转定义、查找引用、格式化、重命名、文档大纲。
- **搜索与替换**：全局搜索支持大小写 / 整词 / 正则、包含与排除过滤、命中高亮、
  未保存缓冲的内存匹配、结果分组与键盘流转，正则模式也可批量替换（一步撤销）。
- **Git**：在项目所在机器（本地或远程）执行 git——状态分组（已暂存 / 变更 /
  未跟踪 / 合并冲突）、状态字母与 basename 行、分支切换、Fetch / Pull / Push、
  提交、历史与提交 diff、逐 hunk 暂存与还原、blame 面板、变更 diff 查看。
- **命令体系**：Ctrl+P 快速打开（`>` 进命令模式、`@` 符号、`:`
  行号、最近文件优先）、Ctrl+Shift+P 命令面板（全部命令可搜）、`keybindings.json`
  自定义快捷键（外部修改即时生效）、问题面板（Ctrl+Shift+M）、持久错误中心、设置面板（Ctrl+,）。
- **编辑器体验**：预览（浮动）标签与中间键关闭、双击浮动文件所在行或其标签将其固定、双击固定标签可重新变为浮动、
  关闭未保存标签可选保存/丢弃/取消、标签右键 Keep Open / Make Preview、标签/文件右键菜单、面包屑可点击跳转、
  Ctrl+N 未命名草稿（Save As 落盘）、>16MiB 大文件只读分块预览、Reveal in Explorer、图片与 Markdown 预览、
  可点目标文件跳转、本地删除进回收站；本地项目有 fsnotify 实时刷新，远程靠后台轮询跟随磁盘变化。
- **多窗口与编辑组**：最多 4 个可嵌套编辑组、组级标签条与独立光标/滚动、组内 Diff/Markdown 预览、
  标签拖拽重排 / 跨组移动 / 拖边分裂、组标签条右侧 × 关闭组、关闭组内最后一个标签自动回收该组；
  Ctrl+Shift+N 新窗口、项目胶囊右键 Open in New Window。
- **设置与外观**：深浅双主题默认跟随系统（也可手动锁定）、窗口缩放（Ctrl+=/-/0）
  并持久化、窗口与编辑器字号、状态栏 LF/CRLF 一键切换、右键菜单与应用主题一致、
  文件夹级 `.vsgo/settings.json` 覆盖（经传输层读取，远程项目同样生效）、每项目会话恢复（打开文件、活动标签、树展开状态）。

## 快速开始

### 下载预编译版

首版提供 Windows 安装包与便携版 exe，见 [Releases](https://github.com/wurenrumian/vsgo/releases/latest)。
macOS / Linux 构建正在验证中。

### 从源码构建

需要 Go（版本见 `go.mod`，较旧版本会自动切换 toolchain）：

```powershell
git clone https://github.com/wurenrumian/vsgo.git
cd vsgo
go tool mygo build   # 产物输出到 build/，如 build\windows-amd64\vsgo.exe
go tool mygo dev     # 开发构建（热重载）
```

## 环境变量

| 变量 | 说明 |
|---|---|
| `VSGO_PROJECT` | 启动时自动打开的项目目录（本地路径），如 `VSGO_PROJECT=D:\Project\foo`。 |
| `VSGO_THEME` | 强制主题：`dark` / `light` / `system`，覆盖设置文件中的主题模式。 |
| `VSGO_NEW_INSTANCE` | 设为 `1` 时允许启动第二个 VSGO 实例（跳过单实例锁）；未设置时再次启动会把路径参数转交已运行实例、打开项目/文件并聚焦其窗口。 |

开发调试变量（`VSGO_SETTINGS` 设置文件重定向、`VSGO_SHOT` / `VSGO_GALLERY` 截图）见下方「开发」。

## 深链

VSGO 注册 `vsgo://` 协议（大小写不敏感），支持两种形式：

- 打开文件并定位：`vsgo://open?path=C%3A%5Cwork%5Cmain.go&line=12&col=3`
  （`path` 为 percent-encoded 的绝对路径，可为文件或目录；`line`/`col` 为 1-based 可选参数，`col` 缺省 1）。
- 打开项目：`vsgo://open?project=C%3A%5Cwork%5Cvsgo`（必须为已存在的目录）。

注册方式按分发形态而异：便携版在每次启动时运行时注册（`RegisterURLScheme`，可重复调用）；
安装版由安装器注册；macOS 由打包配置 `mygo.json` 的 `urlSchemes` 声明。
相对路径、缺失/不存在的目标、未知 host 或参数、非 `vsgo` scheme 等非法链接会被忽略（只记日志），
不会弹出提示或退出应用；同一链接在一次启动内只处理一次。

## 自动更新

- 更新包用 Ed25519 签名校验：公钥在 `mygo.json` 的 `updates.publicKey`，已安装的应用只接受该密钥签名的更新。
- 签名私钥只存放在 CI secret `MYGO_UPDATER_PRIVATE_KEY`（发布工作流构建时注入），**必须另存到密码管理器**；丢失私钥将无法再向已安装用户推送更新。
- 发布 `vX.Y.Z` 标签即触发 release 工作流；各平台的更新归档、delta 增量文件随 Release 资产上传，manifest（`update-*.json`）最后上传。
- 本地 `go tool mygo build` 不设私钥时仍可正常构建，只是跳过更新文件的生成。
- 应用内可通过命令面板的「帮助：检查更新…」手动检查（开发构建会说明无法检查的原因）。

## 设计语言

经典 VS Code 的骨架 + 更柔和的现代语汇：克制的钢蓝强调色、圆角浮卡式面板
（控件 6px、标签 8px、浮层 12px 圆角，面板之间只靠背景色阶区分、不画分隔线）、
深浅双主题跟随系统，文件图标用 Catppuccin 两套风味随主题联动。应用图标为灰蓝
双色圆角方砖 + 白色 Go 吉祥物；仓库 `assets/icon-candidates/` 里存有全部候选图标
与源图。

## 开发

```powershell
go test ./... -count=1
go vet ./...
go tool mygo vet .
go tool staticcheck ./...
```

界面截图回归：`VSGO_SHOT=<png 路径>` 运行 `TestScreenshotUI` 生成单图，
`VSGO_GALLERY=<目录>` 一次生成欢迎页、资源管理器、搜索、源代码管理、问题/错误面板、
SSH 面板、设置面板与命令面板共九张状态图。持久化设置默认写在
`<UserConfigDir>/vsgo/settings.json`（Windows 上为 `%AppData%\vsgo\settings.json`），
原子写（临时文件 + rename）；测试用 `VSGO_SETTINGS` 指向临时文件隔离，绝不读写真实设置。

## 许可

[MIT](LICENSE)
