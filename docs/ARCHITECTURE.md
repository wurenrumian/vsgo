# VSGO 架构

本文记录 VSGO 的实际架构：包边界、并发模型、MyGo 反应式规则与质量门禁。
跨包接口、数据模式与硬不变量见 `CONTRACTS.md`；约束总表见 `AGENTS.md`；
本文与代码冲突时以代码为准，并应回修本文。

## 1. 设计原则与硬约束

- **原生 Go + MyGo**：单一 Go 语言栈，UI 框架为 MyGo（`github.com/egoist/mygo`），
  构建走 `go tool mygo build`，产物为平台原生应用（Windows `.exe`、macOS `.app/.dmg`）。
- **不做终端**（产品决策）：没有内置终端；命令执行走系统终端或远程通道。
- **经典 VS Code 布局**：活动栏 + 侧栏 + 编辑区 + 状态栏，扁平标题栏/标签；
  不改成新式卡片页风格。面板之间只靠背景色差与 `Gap(0)` 分隔，不画 border/分割线；
  卡片用圆角。
- **本地/远程统一抽象**：上层只见 `Transport` 接口（相对路径 + 正斜杠），
  不感知项目文件在本机、经 SSH 在远程机器上还是经 WSL 在发行版里（见 §2 `internal/transport`）。
- **Trust Mode 安全边界**：本机显式打开默认受信；启动恢复与一切远程打开默认受限。
  受限只关三道门——不启动 LSP、不应用文件夹设置（`.vsgo/settings.json`）、
  禁止 Git 写命令——编辑/保存/搜索/文件树照常可用，不是只读浏览模式。
  信任标记只存本机 `state.json`，不向远程机器同步（策略实现见
  `internal/app/trust.go` 的 `resolveTrust`）。
- **子进程不闪窗**：本机拉起的控制台程序（gopls、git、rg 等）一律走
  `internal/procutil` 的 Windows `NoWindow` 启动方式。
- **测试绝不读写真实设置**：测试走 `VSGO_SETTINGS` 临时文件；
  生产代码不得 import `testing`，用 `runningUnderTest()` 判定测试环境。

## 2. 包地图

| 路径 | 职责 |
|---|---|
| `main.go` | 入口：建窗口（隐藏系统标题栏、经典 VS Code 式标题栏自绘）、`VSGO_PROJECT` 启动打开项目、崩溃日志与 panic handler 接线 |
| `internal/transport` | 传输抽象："项目文件所在机器"（本地、远程 SSH 或 WSL 发行版） |
| `internal/workspace` | 项目模型：`Transport` + 惰加载的目录列表，喂文件树 |
| `internal/buffers` | 打开的文档：相对路径 → `Doc` 映射、编码处理、外部变更检测 |
| `internal/gitsvc` | Git：对项目所在机器执行 git，porcelain v2 状态解析与写操作 |
| `internal/lsp` | LSP 管理：服务器进程、JSON-RPC、文档同步、位置换算与编辑器能力 |
| `internal/bg` | 后台任务基础设施：panic 恢复、崩溃日志与 `Gen`/`Ticket` 代数守卫 |
| `internal/launch` | 启动与路由纯逻辑：CLI 旗标、`:line[:col]` 路径分类、`vsgo://` 深链与跨通道去重 |
| `internal/procutil` | 子进程启动（主要是 Windows 无窗口） |
| `internal/settings` | 独立设置存储/合并层：数据模型、规范化、原子分区读写（settings.json / state.json）、3-way 合并与自写哈希抑制 |
| `internal/keybindings` | 独立键位纯逻辑层：`keybindings.json` 条目模型、保留原格式的数组读写、按键 token 解析与冲突分类 |
| `internal/langid` | 扩展名 → LSP languageID 纯映射；`buffers` 与 `lsp` 共用，避免横向依赖 |
| `internal/locales` | 多语言消息目录（`en.json` / `zh-Hans.json` 及 `mygo generate` 产出的强类型访问器 `catalog_gen.go`） |
| `internal/app` | 编辑器外壳：窗口、视图、命令、设置/键位 UI、Git/SSH/WSL 面板 |

版本号单一真相源：`mygo.json` 的 `version` 由 `main.go` 通过 `//go:embed mygo.json` 嵌入读取；
identifier 为 `io.github.wurenrumian.vsgo`。

Windows 安装器通过 `packaging/windows/installer.nsh`（`mygo.json` 的
`windows.installerInclude`）把各关联 ProgID 的 `DefaultIcon` 指向随应用安装的
`resources/windows/file-icons-seti/` 分类型图标；安装时调用随应用安装的
`resources/windows/set-user-path.ps1` 把 `$INSTDIR` 加入当前用户 PATH（保留
`REG_EXPAND_SZ`，可重复安装、不重复追加，卸载时仅移除该项）。扩展名与
`fileAssociations` 的同步由 `TestWindowsInstallerSetiIconsCoverAssociations` 锁定。

### 2.1 `internal/transport`：本地、SSH 与 WSL 同一接口

上层（workspace/buffers/gitsvc/lsp 的文件访问）只调用 `Transport` 接口，
路径一律相对、正斜杠；本地与远程的差异收敛在本包内。

- `transport.go`：接口定义；`local.go`：本地实现（`os/exec` 驱动 git/rg 等）。
- WSL 实现（`wsl.go`）：文件 IO 走 Windows 侧 `\\wsl.localhost\<distro>` 共享，
  执行面走 `wsl.exe --distribution D [--user U] --cd <abs> --exec <prog>`（`procutil.NoWindow`）；
  项目根与 abs 保持发行版内 POSIX 路径（`file:///home/...`，不是 UNC URI）；
  `ListWSLDistros` 解析 UTF-16LE 输出并过滤 docker 自用发行版。
  `CaseInsensitiveTransport` 对 `*SSH`/`*WSL` 一律 false（远程路径大小写敏感）。
- SSH 实现按职责拆分：`ssh.go`（连接对象与 `ConnState`）、`ssh_dial.go`（拨号与认证链）、
  `ssh_keepalive.go`（保活）、`ssh_ops.go`（SFTP 文件操作）、`knownhost.go`
  （known_hosts 校验/写入）、`ssh_config.go`（`~/.ssh/config` 解析）、
  `ssh_agent_windows.go` / `ssh_agent_unix.go`（agent 平台差异）。
- `ConnState` 是原子化（`atomic.Int32`）的连接生命周期状态（`ConnConnected` /
  `ConnLost` / `ConnClosed`，Closed 为终态），供 UI 与重连逻辑无锁读取；状态推进由 SSH 连接对象负责，上层只读。
- `relpath.go`：相对路径规范化（防 `..` 逃逸的基准）。

### 2.2 `internal/workspace` 与 `internal/buffers`

- `workspace`：持有根 `Transport` 与目录的惰加载列表，只做模型，不做 IO 策略。
- `buffers`：`Doc` 映射由 `sync.RWMutex` 保护；`encoding.go` 处理 BOM、UTF-8
  与 CRLF/LF 往返；打开文档时记录外部文件版本，外部变更时走保存冲突流程
  （见 `internal/app` 的 saveconflict 相关代码），不静默覆盖。

### 2.3 `internal/gitsvc`

执行面始终是"项目所在机器"（本地进程、SSH 通道或 WSL 发行版），本包不感知 UI。
文件按职责拆分：`gitsvc.go`（状态解析：porcelain v2、分支）、`ops.go`
（stage/unstage/discard/commit 等写操作）、`stash.go`、`history.go`（log/blame）、
`hunks.go`（hunk 级暂存/丢弃与 diff base）。受限信任模式下写操作被调用方门控。

### 2.4 `internal/lsp`

按生命周期拆分：`manager.go`（多服务器管理与回退链）、`specs.go`（语言服务器
规格：命令、语言 ID、初始化选项）、`lifecycle.go`（拉起/关闭/重启）、
`sync.go` + `syncdiff.go`（文档增量同步）、`requests.go`（诊断/悬停/补全/定义/
引用/格式化/重命名/大纲）、`rpc.go`（JSON-RPC 传输）、`convert.go`
（UTF-16 与 UTF-8 位置换算——LSP 用 UTF-16 列号，本地文本按 UTF-8/字节计）。

### 2.5 `internal/bg` 与 `internal/procutil`

- `bg`：`bg.Go(fn)`/`bg.AfterFunc` 是全仓有限后台任务的统一入口（计入 `bg.Running()`；长生命周期循环如 `pollExternal` 与 fsnotify watcher 走普通 `go`，避免计数永不归零）。每个任务带 panic 恢复：
  恢复值经 `SetPanicHandler`（main 一次性注入）落崩溃日志；handler 自身再 panic
  时被吞掉，日志路径不得反噬进程。任务不得直接碰 UI（见 §3）。
- `procutil`：Windows 下用 `CREATE_NO_WINDOW` + `HideWindow` 启动子进程；
  非 Windows 平台为无操作实现。新增外部进程启动必须走这里。

### 2.6 `internal/settings`

独立的纯标准库设置包（无 UI 依赖）：提供 `Settings`/`Session`/`FileCursor`/`RecentProject`/`FolderPrefs` 数据模型、字段规范化（字重/行高/标尺/字体回退）、v1/v2/v3 兼容加载与原子分区写入（`settings.json` + `state.json`）、多实例 3-way JSON-map 合并引擎（含新版本拒绝写入保护）与 `HashState` 自写抑制。`internal/app` 直接通过类型别名复用其数据结构，只保留 UI 有效值计算与防抖/监视接线。

### 2.7 `internal/app`：按域分组的外壳

`internal/app` 是单包 UI 外壳，文件按域组织（包内互访零成本，所有手写文件保持在 ≤900 行）。完整文件索引：

- **外壳/窗口/生命周期**：`app.go`、`app_state.go`（按域分组的内嵌状态结构）、`view.go`、`window_orchestrator.go`、`window_state.go`、`instance.go`（单实例）、`lifecycle.go`（启动恢复/关闭/欢迎页）、`project.go`、`project_bundle.go`（bundle 表与切换）、`project_registry.go`、`project_ownership.go`、`runtime_hub.go`、`runtime_hub_publish.go`、`presspin.go`、`autosave.go`、`zoom.go`、`resize.go`、`session.go`、`session_layout.go`、`split.go`、`split_layout.go`、`loading_view.go`、`op_diag.go`、`updater.go`（手动优先的更新接线）、`trust.go`、`watcher.go`、`locale.go`。
- **主题/外观/基础视图**：`theme.go`、`motion.go`、`icons.go`、`fileicons.go`、`appicon.go`、`toast_ui.go`、`titlebar.go`、`tabs.go`、`tabs_view.go`、`statusbar.go`、`group_tabs.go`、`group_view.go`、`editor_groups.go`、`editor_findbar.go`、`editor_minimap.go`（缓存、绘制与交互）、`editor_minimap_geometry.go`（纯几何与切片计算）、`editor_only.go`、`editor_smooth_scroll.go`、`editor_jump_scroll.go`、`editor_sticky_scroll.go`（LSP 符号与缩进双轨作用域索引与覆盖层）、`editorwire.go`、`editor_cmds_table.go`、`commands.go`、`cross_window_tab.go`、`tab_drag.go`、`tree_drag.go`、`capsule_drag.go`、`picker.go`、`picker_fuzzy.go`、`picker_view.go`、`problems.go`、`references_panel.go`（底部非模态引用面板）、`errors.go`、`mermaid.go`。
- **侧栏视图（Explorer/Search/SCM/SSH）**：`explorer_view.go`、`explorer_compact.go`、`explorer_tree_actions.go`、`search_view.go`、`search_actions.go`、`search_stream.go`、`search_replace_all.go`、`search_replace_one.go`、`search_header_click.go`、`search_history.go`（最近 20 条查询与逐结果替换预览）、`search_jump.go`、`gitview.go`、`gitview_refs.go`（分支/子模块/工作树列表）、`gitview_commit.go`（提交列表与提交统计浮层）、`git_actions.go`、`git_base_cache.go`、`git_base_prefetch.go`、`git_conflict_actions.go`、`git_conflict_view.go`、`git_diff_actions.go`、`git_graph.go`、`git_graph_view.go`、`git_history_actions.go`、`git_status_helpers.go`、`sshpanel.go`（远程拨号编排，SSH/WSL 共用 `dialRemoteHandled`）、`sshpanel_view.go`（overlay 渲染）、`wslpanel.go` / `wslpanel_view.go`（WSL 面板：发行版列表 + 连接表单，复用 SSH 的文件夹浏览/重连流）、`remote_profile.go`（SSH/WSL 统一远程档案与重连口令）、`remote_open.go`、`remote_reconnect.go`。
- **设置/键位**：`settings.go`、`settings_schema.go`、`settings_merge.go`、`settings_watch.go`、`settings_folder.go`、`settings_ui.go`（面板生命周期/过滤逻辑）、`settings_view.go`（面板视图渲染）、`settings_rows.go`（schema 行数据）、`settings_controls.go`（行控件）、`keybindings.go`、`keybindings_ui.go`、`keybindings_rows.go`（按键视图排序/冲突纯函数）、`keybindings_cache.go`、`language.go`。
- **编辑/文件/LSP**：`editor_save.go`、`editor_save_remote.go`、`editor_window.go`（窗/标签模型与生命周期）、`editor_window_actions.go`（打开/分离/关闭/归位）、`editor_window_view.go`（窗 chrome 与标签条渲染）、`editor_window_drag.go`（拖回宿主的指针/落点判定）、`fileops.go`、`fileops_rename.go`、`fileops_delete.go`、`fileops_trash.go`、`edits.go`、`docsymbols.go`、`blame_inlay.go`、`lsp_actions.go`、`lsp_configuration.go`、`lsp_completion.go`、`lsp_highlights.go`（语义同名高亮）、`secondary_editor.go`。

阅读面的实现约束：sticky scroll 按缓冲版本缓存缩进/Go 声明索引，滚动时二分首个可见行，只算最多两层钉住行；minimap 在缓冲版本或尺寸变化时把行聚合到地图像素行，`Draw` 为 O(地图高度)，不做逐帧全文扫描；两者默认值不同（sticky 开、minimap 关），开关都在 schema 里。面包屑的同级菜单复用 LSP 文档符号的 `Depth` 与父级行范围，不额外请求服务器。搜索历史与替换预览共用一个 150ms 防抖，预览与实际写入走同一 RE2 编译结果。更新器默认 `DisableAutomaticChecks`，所有插件调用都经 `updater.go` 的 recover 守卫，headless 测试不依赖插件存在。

单文件规模保持在 ≤900 行；拆分必须是纯文件级搬迁（符号集不变、行为不变）。

## 3. 并发与线程模型

三方分工，边界靠"回 UI 线程"收口：

- **UI 线程**：唯一允许构建视图、写信号、碰窗口状态的线程。MyGo 的构建与事件
  回调都在此运行。
- **`bg.Go` 工作线程与长生命周期协程**：有限后台任务（文件读写、git、LSP RPC、SSH 拨号、目录列举等）
  在 `bg.Go` 里执行，结果经 `postRun` 投递回 UI 线程后才改信号/视图；长生命周期轮询/监听循环
  （如 `pollExternal`、fsnotify watcher）走普通 `go` 并绑定 bundle/root `ctx`。
  远程 `Transport` IO 严禁在 UI 线程同步阻塞；本机同步 IO 仅保留少量短小路径（如本地 `saveDocPlain`、
  本地冲突检查/重载、启动或显式菜单动作中的本地 `Stat`/`Read`）。
  工作线程内禁止直接调用 UI API。
- **`postRun` 封送**：`App.postRun`（`app.go`）把闭包排到 UI 线程执行；
  无窗口上下文时按既有降级语义处理。所有跨线程回写必须经它。

项目切换的正确性由 `projectBundle` 守卫（`project_bundle.go`）：

- **一个窗口只承载一个项目**（`maxBundles = 1`）：每个打开的项目是一个 bundle
  （buffers、LSP、git、transport 的集合），打开另一个项目会先 settle 当前 bundle
  的脏文档，再标记 `destroyed`、取消其 context，然后在同一窗口打开新项目；
  `App` 只认 `bundleIsActive(b) && !b.destroyed` 为当前 bundle。
- 标题栏的项目胶囊是跨窗口的项目清单（`project_registry.go`）：所有窗口看到同一组、
  同一顺序；点击本窗口的项目即切换，点击别的窗口的项目聚焦其 owning window，
  项目 key 在进程内只有一个 owner 窗口（`claimProject`）。
- 后台任务在回写前必须自检 `bundleIsActive` 且未销毁，否则丢弃结果；
  任务内阻塞的 IO/RPC 必须挂 bundle 的 `context.Context`，切换时被取消。
- 单飞与代数（generation）模式用于请求竞态收敛：SSH 拨号（`dialSeq` 单飞）、
  文件夹浏览（`sshBrowse.gen`）等，迟到结果按代数丢弃，绝不激活过期 bundle。

锁纪律：

- `buffers` 的 `RWMutex`、各状态结构锁只保护内存状态，**不得持锁跨 IO 或跨 UI 投递**；
  需要 IO 时先快照（拷贝路径/内容），放锁后执行，结果回来后重新校验代数再写入。
- 信号的读写以 `Get`（跟踪读）/`Peek`（无跟踪读）区分语境（见 §4）。

## 4. MyGo 反应式与布局规则

- **`ui.DynamicOn` 键控分桶**：重组粒度用可比较的 key 结构体分桶，
  如 `view.go` 的 `editorAreaKey{twoPanes, narrow}`——key 不变则不重建该子树。
- **单挂载外壳**：`mainArea`/`editorArea` 是一次挂载的稳定同级节点，
  内容切换走其内部的 `DynamicOn`/`Show`，不要在 View 顶层反复增删挂载点。
- **`ui.Dynamic` 内不写信号**：动态子树构建期间禁止 `Set` 信号（会触发重入）；
  实在需要"建前同步值"时，在构建外（如控制器的 watch 回调里）用 `Peek` 读取后写入。
  在渲染里要读最新值用 `Get` 跟踪订阅，要绕开订阅用 `Peek`。
- **原地变更用 `Signal.Notify()`**：信号指向的切片/映射原地改完后调用 `Notify()`
  通知订阅者，不要用"重新赋值一个等价新值"绕订阅。
- **`Fill` + 父 padding 规则**：需要右间距时加父容器的 Padding，
  不要给 `Fill` 元素加 margin（会溢出窗口右缘）。分隔只靠背景色差 + `Gap(0)`，
  不加 border（见 §1）。
- **浮层走绝对定位**：设置面板、连接面板等用绝对定位 + `ZIndex` 的 overlay
  （picker 模式），不进主列流——流内定位会被 Fill 高度的编辑区绘制覆盖而不可点击。

## 5. 测试与质量门禁

- **无头 UI 测试**：`ui.NewTester(a.View, w, h)` 在进程内驱动真实 View 构建与事件，
  断言以信号状态与文本节点为准，不依赖真实窗口。
- **设置隔离**：测试设 `VSGO_SETTINGS` 指向临时文件；`settingsPath()` 在测试下
  返回空（`runningUnderTest()` 置位 + argv0 `.test` 后缀双检，
  `settings_detect_test.go`），任何测试不得触碰真实用户设置。
- **快速与全量**：`go test ./... -short` 跳过最慢的夹具重测试（本地快筛用）；
  CI 跑全量（Windows app 用预编译 `tools/testshard` 无 `-short` 分片）。新增耗时夹具应登记进 `-short` 的跳过集。
- **CI**（`.github/workflows/ci.yml`，`master` push 与 PR 触发）：提交 blob 级 `gofmt`
  为空、`go vet ./...`、`go tool mygo vet .`、`go tool mygo i18n check -generated`、
  `go tool staticcheck ./...`；Ubuntu 跑 `go test -race ./...`，Windows 跑普通全量测试；
  Linux 上另有 darwin/arm64 交叉编译检查（无 macOS runner）。
- **发布门禁**（`release.yml` 的 verify/publish job）：打 tag 或 `workflow_dispatch` 传 `tag` 时先过
  gofmt/vet/mygo vet/staticcheck/`go test -race` 全套，verify 只建 draft Release；
  `build-all`/`setup-windows`/`package-macos`（`macos-latest`）上传产物后由 `publish`
  调 `tools/releasecheck` 校验精确文件名、非零 size、`SHA256SUMS` 与签名 update manifest 引用并转正；
  仅显式 `workflow_dispatch` `allow_partial=true` 才允许省略 macOS `.dmg`/`.pkg` 并在 Release 说明标注。

本地提交前最小自检：

```powershell
go test ./... -short -count=1   # 快筛
go vet ./... ; go tool mygo vet . ; go tool staticcheck ./...
gofmt -l .                      # 必须为空
go tool mygo build              # 正式构建（产物 build\windows-amd64\vsgo.exe）
```
