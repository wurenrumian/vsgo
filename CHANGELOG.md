# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/) 格式，版本号见
`mygo.json` 的 `version`。

## [2.6.0] - 2027-01-01

### 新增

- **WSL 独立 Transport**：新增 `internal/transport/wsl.go`，文件 IO 走 `\wsl.localhost\<distro>` 共享，
  执行面走 `wsl.exe [--user U] --distribution D --cd <abs> --exec <prog>`（无控制台窗），
  项目根与 `file://` URI 保持发行版内 POSIX 路径；`ListWSLDistros` 解码 UTF-16LE 并过滤 docker 自用发行版；
  `CaseInsensitiveTransport` 对 WSL 同 SSH 按大小写敏感；`WSL.HomeAbs()` 惰性解析登录主目录。
- **WSL 连接面板与远程档案统一**：`internal/app/remote_profile.go` 把 SSH/WSL 统一为 `remoteProfile`
  （`Kind=ssh|wsl`），最近项目新增 `Kind="wsl"`/`Distro` 与会话键 `wsl|distro|user|root`，
  重连/跨窗/会话恢复/标题栏胶囊/picker/信任判定按类型分派；新增 WSL 浮层——发行版列表
  （最近项目 + 已装发行版）与连接表单（发行版、用户、文件夹 + 面板内文件夹浏览，拨号可 Escape 取消），
  与 SSH 共用抽出的文件夹浏览视图；命令 `workbench.action.remote.connectWSL`、picker `addproject-wsl`
  行与欢迎页「Connect to WSL…」按钮；en/zh-Hans +20 messages（1151 messages，命令 159 条）。

### 修复

- **提交卡片「无删除行」断言依赖日期**：`TestCommitCardNumstat` 原先用子串 `HasText("-0")` 检查未渲染 `-0`，
  会命中提交日期（如 `2027-01-01`），改为文本节点精确比较。

### 工程

- 新增 `internal/transport/wsl_test.go` 与 `internal/app/wslpanel_test.go`；
  `README.md`、`docs/ARCHITECTURE.md`、`docs/CONTRACTS.md` 同步 WSL 传输与面板。

## [2.5.0] - 2026-12-26

### 优化

- **MyGo UI 响应式与渲染热路径**：设置页拖动窗口改用 `winSize.Peek()` 消除逐像素整行重建，行 hover 与分类导航改用原生 `GroupHover` / `s.Hover` / `s.Checked` 并缓存等宽字体枚举；收窄 `DynamicOn` 依赖键，为搜索统计与高亮行、树展开索引、状态栏行列/选区计数（零大字符串拷贝）、快速打开候选集、Commit 统计引入细粒度 `ui.NewMemo`；远程目录浏览器与 SCM Hunks 改为 `ui.List` 虚拟列表，快捷键行补齐 `Equal` 与估算行高，minimap 复用 `*image.RGBA` 缓冲，sticky scroll 结果缓存，Mermaid 预览防抖定时器按 surface 绑定清理。
- **并发与性能加固**：远程 Reload/Save 拆分为后台 I/O 与 UI 态回写两阶段；LSP 多服务并发关闭并加 1500ms watchdog、取消请求异步发送、`lineDiff` 零分配前后缀扫描、`WaitSynced` 改用事件广播、兼容 LSP 3.17 `WorkspaceFolder` glob 语法、`compile_commands.json` 增加 32 MiB 上限；`encodeRunes` 改为栈缓冲流式转码；`kidsOf` 预计算小写排序键；Git `Pull` 统一先锁 `net` 再锁 `cmd`；`MapKeyEqual` 增加 `bytes.Equal` 快路径；`ParseFolderPrefs` 按白名单过滤目录级键。
- **依赖升级与框架适配**：升级 `mygo v1.0.0-beta.14 → v1.0.0-beta.16`、`fsnotify v1.9.0 → v1.10.1`、`x/crypto v0.57.0 → v0.62.0`、`x/text v0.43.0 → v0.45.0`；适配 `markdown.Options.OnLink` 新签名，`DiffView` 外层使用非虚拟 `ui.Column` 包裹以保留平滑滚轮、缩放与水平滚动透传。
- **代码现代化与去重**：全仓执行 `go fix ./...` 与 `gofmt`；`settings_rows.go` 四个 32 分支 switch 合并为查表（净删约 240 行）；拆分 `motion_test.go` 为 `motion_test.go` 与 `motion_workbench_test.go`；测试子进程补齐 `procutil.NoWindow`。

### 修复

- **传输安全与路径隔离**：SSH nvm 探测参数改用 `shellQuote` 防注入；本地/SSH 统一经 `relToAbsStrict` 拦截路径穿越并禁止根目录写操作；修复 `List(ctx, "")` 的 symlink 路径拼接与 Windows `gitEnv` 大小写去重；非 22 端口不再匹配裸主机名；`expandHome` 兼容 Windows `~\…`；`Write`/`Remove` 补齐取消支持。
- **编辑器与工作台**：受限模式 LSP 高亮改为静默跳过并忽略二进制文件，不再每次按键/点击弹 toast；修复 `kbCountsMemo` 比较器反转；替换/全部替换补齐只读、截断、二进制与外部未保存文档拦截；`FinishSaveAs` 增加版本守卫防止另存期间新编辑被误标保存；修复 UTF-16 不可表示字符替换字节；远程重连补齐归属校验与取消回滚、跨窗拖拽存活校验、LSP 请求超时与取消静默；信任切换及远程目录配置同步刷新 LSP 与目录；`openProjectIntent` 失败短路；Git 写操作提前受限拦截，丢弃未跟踪文件同步关闭缓冲并刷新树。
- **后端正确性**：`parseLocations` 空数组不再误报 JSON 解析错误；`FileList` 增加 `--full-name` 修复 git 子目录项目 Quick Open 路径错位；`ConflictStages` 仅忽略明确缺失对象错误；修复 `settingsMod` 跨 goroutine 数据竞争、`refreshGit` 覆盖取消与退出清理；清理未使用的 `documentSymbols`；补齐 `Pull`/历史与图谱详情取消传播及窗口/项目切换残留任务清理。

### 工程

- 新增 `langid`、`parseLocations`、传输安全、git 子目录、save/reload 竞争、app 审计回归等 6 个专项测试文件，并扩充分片器与键位测试；同步更新 `AGENTS.md` 与 `docs/TESTING.md`。
- CI 增加 `go mod tidy -diff` 检查与 Windows `-count=1`；Release 增加 Windows 测试前置门禁、`releasecheck -verify-hashes` 真实产物哈希校验，以及签名发布时强制校验 darwin 更新清单。

## [2.3.1] - 2026-12-25

### 新增

- **系统拖入文件/文件夹打开**：为所有主窗口及独立编辑器窗口注册 `Window.OnFileDrop`，拖入目录打开或聚焦所属项目（拖入非焦点窗口直接落在该窗口、纯编辑窗口自动升级为项目视图），拖入文件按所属项目多窗路由或以只读外部文档打开，欢迎页拖入文件走纯编辑模式。
- **Quick Open 最近文件跨会话持久化**：`Session.Recent` 按项目持久化最近访问文件并在重启恢复时保留原顺序；文件/目录重命名与删除均同步维护 MRU。
- **Diff 工具栏忽略空白切换**：Diff 工具栏新增空白开关按钮切换 `DiffState.IgnoreWhitespace`，补齐中英文案与 locale catalog（1131 messages）。

### 优化

- **快捷键异步写盘与 Git Graph 缓存**：快捷键录制/重置/解绑写盘迁入后台串行队列（`kbWriteTail`）并回 UI 重载；Git Graph 预折叠搜索字段缓存进 `commitListModel` 并按 HEAD/分支/Ahead-Behind 缓存日志，非暂存类 Git 操作与提交自动失效缓存。
- **工程与文档卫生**：纯搬迁拆分 `gitview.go`（`gitview_refs.go` / `gitview_commit.go`）与 `editor_minimap.go`（`editor_minimap_geometry.go`），全仓手写文件保持 `≤ 900` 行；同步 `docs/ARCHITECTURE.md` 文件索引与 `docs/TESTING.md` macOS 发布门禁说明。

### 修复

- **编辑器状态/文档引用与帧循环生命周期泄漏**：移除只写不读永久钉住 `*editor.State` 的 `topBarLayouts`；统一 `releaseEditorState` / `releaseBuffersDocs` / `stopGroupMotion`，在关文档、移除分屏、重置/恢复布局、销毁/重建项目 bundle 与关窗时清理 `wiredStates`、`saveRevs`、`pendingSaves`、`saveChainInFlight` 并停止在途搜索跳转/平滑滚动与 minimap 缩略条帧循环。
- **并发取消链补齐**：`internal/lsp/clangd.go` 四处配置与版本探测改为派生自 `Manager.lifeCtx` 并在取消时早退；SSH 目录浏览器拨号改为派生自应用 `rootContext()`。

## [2.3.0] - 2026-12-22

### 新增

- **查找 / 跳转行栏协同与长文档延迟搜索**：`Ctrl+F` 与 `Ctrl+G` 可在主编辑器和 Diff 视图中共存（右上角右缘对齐、随替换行下移），按键互通且支持按焦点独立关闭；Find 查询/导航与 Go to Line 预览/提交/取消接入 130ms 平滑滚动（随外部滚动自动取消）；长文档（≥1000 行）开栏窗口延后跳转并做 90ms 输入防抖，计算期间在固定宽状态槽展示 `ui.Spinner()` 加载动画。
- **Git Graph / SCM 异步状态与错误态**：Git Graph 切换提交详情前先清空旧状态并取消旧请求，详情与日志加载失败提供中英错误文案与 `recordOpErrorLimited` 提示（locale en/zh +3 → 1129 messages）；SCM `loadFileHunks` 改为跨文件清空/同文件刷新保留并支持取消；提交统计卡片补齐加载占位、清空、取消与去重。

### 修复

- **长文档 `Ctrl+F` / `Ctrl+G` 弹出动画掉帧**：定位 `drawMinimap` 在 `Draw` 内调用 `st.LineTop()` 与 `st.Cursor()` 会触发上游 MyGo `editor.State.ensure() -> ed.update()`（已在 `egoist/mygo#4285` 上报），造成长文档（13k+ 行）单帧卡顿 140–162ms。改用 `minimapEditorLineH` 估算可见范围与总高度、经 `postRun` 在 `Draw` 外同步光标行号，并将 minimap 代码条合并为单张缓存 `*ui.Bitmap` 绘制，恢复满 144Hz 弹出动画。
- **左侧活动栏切换侧栏画面重叠**：移除 `styleViewSwitchMotion` 的 `s.Exit(s.Opacity(0))`，切换 `Explorer` / `Search` / `Source Control`（及 SSH/设置窄屏/远程目录浏览器等视图）时立即卸载旧页、新页独立淡入上移，消除 110ms 双页重叠。
- **活动栏与浮层视觉修复**：活动栏顶部图标改为与底部按钮一致的声明式 hover/pressed/checked 样式；恢复 `Picker` / `RemoteFolderBrowser` 根节点 `styleBackdropMotion` 修复进出场动画丢失（保持无遮罩 quick overlay）；SCM「不是 Git 仓库」空状态精简无关控件并重绘居中空心分支图标与错误角标。

### 优化

- **工作台动效与主题渐变补全**：Minimap 显隐改为响应式 `minimapOn` 信号驱动的 `Collapse`/`Opacity` 过渡与滑块 alpha 平滑插值（含 900ms 空闲淡出）；补齐 `motionFade`/`motionSlide`/`motionCollapse`/`motionCollapseFast` 及各工作台表面的主题切换 Oklab 渐变；新增 `motionDialogHeight` 卡片高度形变（SSH/RemoteBrowser/CommitStat）及 Diff/冲突/Settings 窄屏/SSH 表单 keyed 切换过渡；标题栏项目胶囊改 `motionTabChip` 换序，统一 `styleModalScrim` 模态遮罩。

## [2.1.2] - 2026-12-21

### 优化

- **Git Graph 哈希索引**：`commitListModel` 构建 `hash→index` 映射，图列绘制（`gitGraphWideCell`）、选中分支焦点（`gitGraphFocusLine`）与详情栏查询（`gitGraphCommitByHash`）从每次 O(N) 线性扫描改为 O(1)；新增 500 条提交索引单测。
- **动效收尾**：Git Graph 详情切换改为 `DynamicOn(graphSel)` keyed 淡入上移；`motionDialog`/`motionPop` 补主题色与阴影过渡，设置输入框/下拉/步进器/分段控件、设置搜索框、编辑器查找栏、搜索与替换、picker 与 Git Graph 筛选输入框接入 `motionTheme`；侧栏视图切换改用 `DynamicOn(activity)` 并给旧视图补退出淡出，交叉淡化不闪白框。
- **远程 Save As 与跨窗重开异步化**：`buffers` 新增 `WriteAsContext`/`FinishSaveAs`，远端 Save As 在后台完成 `MkdirAll`、写盘与 `Stat`，回 UI 线程再重键文档与接线；跨窗重开标签改为 `openRelAsyncThen` 预拉后再移出源标签，UI 线程不再同步远端读写；新增阻塞 Transport 回归测试。
- **文档与工程卫生**：`docs/ARCHITECTURE.md` §2.7 改为按域的完整 `internal/app` 文件索引（117 个非测试 `.go` 全覆盖）；README 环境变量表补 `VSGO_REPO_DIR` 与截图相关变量（`VSGO_VIEW`、`VSGO_MINIMAP`）。

## [2.1.1] - 2026-12-21

### 优化

- **界面文案中英双语补齐**：新增 274 条 en / zh-Hans 消息（852→1126），覆盖 Git Graph、SSH 面板、搜索与替换、Errors、欢迎页、资源管理器、标签/冲突/差异工具栏、设置、快捷键、主题/语言选择器、远程横幅与系统状态、原生对话框标题；中文模式下主流程不再混入英文；新增 `i18n_ui_hardcode_test.go`（UI 英文硬编码扫描闸门 + en/zh 关键文案断言）。
- **mygo 框架升级至 `v1.0.0-beta.14`**：获得编辑器视口响应式状态、keyed `Block` 跨 `SetBlocks` 保留、`Element.ScrollTo` 不改光标、Windows 首帧不空白、`Reconcile` 分配优化等上游修复与能力；`go tool mygo generate` 重生成 locale catalog（`Catalog.Say` 调用格式）。

## [2.1.0] - 2026-12-20

### 优化

- **搜索与快速打开热路径提速**：`findLiteral` 预折叠 query 并增加 ASCII 零分配快扫与 Unicode 流式匹配；`matchBufferContent` 改为行迭代免 `strings.Split`；脏缓冲扫描移入后台线程（UI 线程仅取 `Snapshot()`）；流式搜索在入队时一次性标注命中区间，不再每 80ms 重扫累计列表；新增 `picker_fuzzy.go` 的 `fuzzyMatcher` 预计算 query rune 并走 ASCII 快路径。
- **远程项目主路径异步化**：SCM `openDiff`/`openDiffPreview`/`openDiffAtLine`、编辑器窗跳转、Markdown 相对链接与远端新建文件统一异步预拉后再落地（`preloadDocThen` 前移 ticket 取消在途请求）；重连 `redialRemoteVariant` 在后台 `prefetchRemoteRestore` 后再提交 bundle 重建与文档恢复；远程 `.vsgo/settings.json` 写入改为按 bundle 串行后台队列；`applyEditsThen` 后台预拉未打开的远程目标文件。

### 修复

- **资源管理器文件夹收回动画与箭头同步**：收回文件夹时，子列表收起期间保持 `treeViewOpen` 行挂载并播放折叠动画；左侧箭头旋转改为结合 `treeCollapseVer` 与 `treeOpen.Has(rel)`，点击收回的同一帧即同步从 `90°` 转回 `0°`，不再等子列表收完才转。同步新增 `treeViewNodeAt` 对齐 `arrow.OnClick` 索引，避免上方折叠中点错行。
- **远程设置与保存链可靠性加固**：`folderPrefTail` 按 `projectBundle` 隔离并在 `bg.Go` 顶层 `defer close(next)`、等待前序时响应 `ctx.Done()`；`writeFolderPrefs` 透传解析错误（不再因手改错类型字段把内存 `a.folder` 清零）；`applyEditsThenGuard` 在 `saveStepTimeout` 超时或文档版本变更后丢弃迟到的远程预拉编辑。
- **LSP 与 Git Graph 稳定性修复**：`lsp.Manager.rootMarkerExists` 改用管理器 `lifeCtx` 且仅对 `os.ErrNotExist` 写负缓存，避免瞬时 SSH 超时/抖动中毒 30s；`gitGraphWideCell` 改为监听 `commitListModel.rev`，修复同 hash 同条数但车道几何变化时不重绘；移除 `writeSettingsPartitionsData` 外层重复的 3 次重试。
- **防御性加固**：`Local.Rename` / `SSH.Rename` 补齐 `CleanRel` 校验（拒绝空串、`.`、逃逸与绝对路径）；macOS `trash` 命令补 `--`；`tree_drag.go` 本地 `Stat` 改用 `a.gitCtx()`。

## [2.0.3] - 2026-12-19

### 修复

- **资源管理器树行展开动画恢复**：`Tree.Prefix` 会重置行样式，之前 `RowStyle(styleTreeRowMotion)` 设在 `Prefix` 之前会被覆盖，导致文件夹展开时新行高度折叠/淡入动画丢失；现将行样式移到 `Prefix` 之后应用，并强化回归测试断言新行在展开过程中的真实位置变化。

## [2.0.2] - 2026-12-19

### 修复

- **侧边 Markdown 预览关闭收回动画**：关闭分栏预览（眼睛按钮、模式菜单、`Ctrl+Shift+V`、预览标签关闭按钮及关闭预览分组）时，不再瞬间移除空分组，而是将预览窗格在 140ms 内沿分隔轴平滑收回、裁剪内容后再清理布局；从侧边预览切换到其他预览模式时仅关闭被收回的旧分组，不影响新打开的预览。

## [2.0.1] - 2026-12-19

### 修复

- **远程保存后关闭与退出状态机闭环**：新增 `pendingSaves` / `pendingQuit` 状态跟踪，仅在对应项目活跃、文档未变、写盘成功且仍 clean 时续接关标签或多文档退出；失败、冲突、取消或保存中继续编辑均清理待续状态并保留文档。
- **EOL 切换收敛统一保存链**：显式执行保存冲突检查、远程后台异步写入、不触发 LSP format/organize-imports；失败或取消自动回滚原 EOL。
- **保存状态 UI 失效与 dirty dot 回归**：新增 per-doc `saveRevs` 信号并在保存、Reload、Save As 与外部重载后刷新主窗标签、preview 斜体、卫星编辑器窗与单文件窗，关闭文档时回收，补齐 `Unsaved <file>` 无障碍标签。
- **设置页行控件右溢**：将设置行控件列从固定 `Width(220)` 改为 `MinWidth(220)` + `NoShrink(true)`，修复「重置」与主题分段控件并排时中文「浅色」戳出悬停灰底、英文 `Light` 被裁成 `Lig` 的问题。
- **搜索文件头误折叠**：修复 `search.sel` watcher 误折叠文件头的问题，单击展开并跳首命中、双击折叠无误跳、chevron 单独切换折叠。

### 优化

- **搜索与设置体验**：搜索面板工具条新增「全部折叠 / 全部展开」按钮；拉开暗/亮两套主题下设置行悬停底色与控件底色对比层级（零边框）。
- **低风险内存优化**：`buffers.Doc.savedText` 替换为 40 字节 SHA-256 指纹（`savedHash`/`savedLen`），消除打开文本文件的整份副本与保存时额外的 `buf.String()` 拷贝；非图片二进制预览不再常驻原始 `ImageData`；关标签释放 `docSyms`/`docSymsRequested`，切走项目清空 `mermaidCache`。
- **工程卫生与发布门禁**：新增纯标准库 `tools/releasecheck` 校验 Release 精确资产、`SHA256SUMS-*` 与更新清单，`publish` 改为等待 `package-macos`（仅显式 `allow_partial=true` 才允许省略）；拆分超线文件 `git_diff_actions.go`（全仓手写 Go 文件 `≤ 888` 行），收拢 `searchHeaderClick` 状态机并补纯单测；对齐 `docs/ARCHITECTURE.md` 与 `docs/CONTRACTS.md`（`SchemaVersion = 4`），修复 `internal/app/` 内 115 处历史截断注释。

## [2.0.0] - 2026-12-18

### 新增

- **Git Graph 提交图标签页**：新增独立的 `Git Graph` 标签页与 `Git: Open Graph` 命令，以 8 色圆角曲线绘制分支/合并图，使用结构化 ref 装饰（`HEAD`、本地/远程分支、标签），支持提交详情侧栏、键盘上下选择与 Enter 聚焦提交，并在 SCM 标题栏提供入口。
- **工作台动画系统 2.0**：基于 MyGo 原生弹簧/Oklab/ContentTransition 统一升级交互反馈——活跃指示条与选中态颜色平滑过渡、标签页展开/收起/替换并保持在原槽位、分栏打开按比例弹簧展开并带新窗格淡入、右键/下拉菜单弹出、Toast 进出堆叠、状态栏项折叠与数字滚动、悬停提示 900ms 延迟与淡入淡出、加载 Spinner、列表与树行折叠及 `MoveAnimation`、可拖动滚动条（8px 圆角）与分隔条悬停/拖动指示线。
- **搜索结果打开方式设置**：新增 `searchOpenMode`（默认 `side` 侧栏分屏，可切换 `float` 浮动预览标签页），位于设置 General 分类并支持中英文标题、说明与枚举标签。
- **SCM 浮动预览**：在 Source Control 单击文件、working diff 或 commit 文件时，以浮动预览标签打开文件与 Diff；双击标签或显式打开会固定，预览状态随项目和会话持久化。

### 优化

- **搜索面板与跳转体验**：Aa/ab/.* 合并为圆角分段控件并保留选中 hover 底色，结果计数右对齐，文件头使用 Semibold 文件名、缩进路径 tooltip、圆角计数徽标与未保存标记，结果行对齐等宽行号并高亮命中词；切换预览文件时内容区淡入上移而不闪烁窗格，点击结果在同文件/跨文件/侧栏分屏中平滑滚动（190ms ease-out）并对目标行播放 620ms 琥珀色脉冲，快速连点自动取消上一轮动画。
- **设置页切场动画**：切换分类、作用域、已修改筛选或搜索词时列表内容淡入上移，标题与副标题平滑过渡；修改具体设置值只更新控件，不重播整页动画。
- **搜索侧栏分屏稳定性与复用**：复用专用搜索预览分屏，不再替换时重播窗格弹出动画；主窗格为干净浮动预览时保留并固定该预览，避免清空主组导致分屏被移除。
- **编辑器与面板细节**：编辑器标签、独立窗口标签、底栏标签、设置分类、Git Graph 作用域、活动栏与项目胶囊在 hover 时保持选中表面色；移除白框内容区整块切换闪烁与设置列表整块跳动；SCM 提交记录滚动区预留右侧间距；查找替换弹窗改为每次打开时从内容容器弹出并减小阴影；plaintext 语言选择器支持二次点击关闭。

### 修复

- 修复同文件搜索跳转没有滚动动画（`GoTo` 仅设置 pending reveal 导致目标位置等于起点）的问题。
- 修复搜索侧栏分屏在浮动预览场景下失效、所有结果都变成浮动标签页的问题。
- 修复浮动预览标签替换时从右侧滑入的整宽位移，改为旧标签收起后新标签从原槽位展开。
- 修复选中标签 hover 丢失选中态、设置页切换时整页跳动及底栏面板动画下尺寸断言不稳定等回归。

## [1.7.0] - 2026-12-17

### 优化

- **稳定性、性能与工程加固（Wave 1–3）**：LSP 生命周期/并发与保存链路异步化、测试默认禁真实 `gopls` 并恢复 Windows 无 `-short` 分片全量；SSH 握手/SFTP 超时、命令探测合批与 `SIGTERM` 透传，远程打开/跳转/会话恢复后台预拉，DiffBase 在远程首帧同步安装（消除 gutter +6px 横跳）；缓存回收与 `bg.Gen` 守卫；流式搜索结果后台标注排序、JSX 单行扫描线性化、快捷键/提交列表 `ui.List` 虚拟化与 memo；`testshard` 预编译与 Windows 命令行分片、CI/Release 触发与 draft→publish 流程加固；`runtimeHub` 后台串行写盘、`keybindings.WriteRaws` 原子写盘、`buffers → lsp` 解耦（`internal/langid`）。

## [1.6.3] - 2026-12-15

### 优化

- **设置页重置按钮左置**：用户与文件夹作用域的“重置 / 继承”按钮移到设置控件左侧，控件列仍保持固定宽度并右对齐，按钮出现时不会推动控件左右跳动。

## [1.6.2] - 2026-12-15

### 修复

- **修复自定义快捷键后新旧快捷键同时失效**：`keybindings.json` 中的 `-command` 解绑行与用户改键指向同一 chord 时改为按 chord 合并解析，用户正绑定始终优先；与命令默认键无关的 `-command` 行不再误吞其他默认快捷键。
- **修复应用命令改键与旧默认键残留**：改绑应用命令会关闭其原默认快捷键，解绑占位统一先于用户绑定注册，避免互相遮蔽；快捷键面板冲突表不再把已被改键或移除的默认键计为占用。
- **修复多默认键编辑器命令移除不彻底**：在快捷键面板移除带有多个默认键的编辑器命令（如 Redo 的 `Ctrl+Shift+Z` / `Ctrl+Y`）时会解绑其全部默认键，重置后完整恢复。

## [1.6.1] - 2026-12-15

### 新增

- **Windows 安装器内置 Seti 分类型文件图标**：53 个 `fileAssociations` 对应的 ProgID `DefaultIcon` 安装后指向随应用分发的 `file-icons-seti\*.ico`，不再使用通用 `vsgo.exe` 图标。
- **Windows 安装器自动注册用户 PATH**：安装时把安装目录加入 `HKCU\Environment\Path`，保留 `REG_EXPAND_SZ` 与已有超长 PATH，重复安装不重复追加；卸载时只移除 VSGO 添加的项，并广播 `WM_SETTINGCHANGE`。

## [1.6.0] - 2026-12-15

### 新增

- **JSX / TSX 专属语法高亮**：`.jsx` / `.tsx` 新增 JSX 感知词法高亮（标签、属性与文本子节点正确区分，TSX 泛型与比较运算不误判）。
- **Diff 阅读器升级**：工具栏新增 `+add/-del` 统计、Hunk 步进、Split/Unified 切换、上下文展开/折叠与自动换行；SCM 拆分 Staged Diff 与 Working Diff，Hunk 行支持点击直跳。
- **非模态 References 面板**：`Shift+F12` 多结果打开底部 `References` 标签页，带源码行片段，点击跳转不关闭面板。
- **LSP 阅读增强**：接入 `textDocument/documentHighlight`（读/写语义着色）、诊断 Quick Fix 透传、保留符号种类并用于 Sticky Scroll、Minimap 补画诊断与光标概览标记、`Format` 遵守 Go/Makefile 制表符缩进。
- **阅读连贯性与命令**：补齐 `Alt+←/→` 跳转历史、shebang 高亮、非 LSP 语言模式选择器，并新增 10 条命令（重启 LSP、折叠/展开、跳括号、上下 Hunk、Diff 布局、References 等）。
- **跨平台与 SSH 能力**：macOS/Linux 本地删除走系统回收站；SSH 补齐 `ProxyJump`、`IdentityAgent`、多 `IdentityFile`/`IdentitiesOnly` 与 `~/.ssh/config` 块级 `Include`。
- **全量中文化**：补齐右键菜单、主标题栏与 125 条框架编辑命令的中英文案（locale 844 条）。

### 稳定性修复

- **修复 LSP 开/关标签卡死 UI**：`Track`/`Untrack` 脱离 `syncMu`，主动停服不再误报失败；崩溃退出自动清空陈旧诊断，补全触发字符读取服务端声明并支持 `AdditionalTextEdits`，`workspace/configuration` 保留未知配置段并支持点分下钻。
- **修复并发与定时器问题**：外部变更轮询竞态与取消透传、搜索/预览/工作区符号定时器与 `rg` 进程收口；搜索词清空立即取消在途搜索，远程缺 `rg` 明确提示。
- **修复核心交互 Bug**：`F8` 多文件诊断跳转死循环；Git Merge Commit 文件列表与重命名历史；深链去重 TTL 与第二实例环境隔离；SSH 重连保留 Untitled 草稿并标记远端冲突。
- **修复已有阅读面细节**：Markdown 预览 150ms 输入防抖、跨 Mermaid 块 `#anchor` 跳转、大文件持久截断提示条、提交卡片完整正文 `%b` 与「加载更多」、本地 watcher 补 `WatchedCreated` 与未展开父目录监听。
- **更新器闭环**：原生更新窗开关回写 `settings.json`，网络失败或 dev 构建即时复位 `Checking…` 并记入 Errors 面板，区分「可更新」与「已下载待重启」。

### 性能与工程

- **大仓库与远程流畅度**：剩余 UI 线程同步 `Transport` IO 全部移至后台；`gitsvc` 保守保留 `-c core.fsmonitor=false`、读写锁与网络锁解耦、跳过无子模块的 `submodule status`；缓存 `git ls-files` 与 LSP `findRoot`；`WalkAllCtx` 防符号链接环并剪枝常见目录；SSH 保活 3 次超时容错、取消先发 `SIGTERM`、细化 `resolveContext` 锁与路径。
- **架构与发布工程**：抽离纯标准库 `internal/keybindings`、移除 `FolderPrefs` 手工镜像、`main.go` 嵌入 `mygo.json` 单一版本源；纯搬迁拆分全部超 900 行手写文件；加固 `release.yml`/`ci.yml`（消除并行 Release 竞态、CI 补 `i18n check -generated` 与 Windows 4 分片 `testshard`）；慢测试补 `testing.Short()` 分层。

### 修复

- 本地项目首开文件的 `DiffBase` 保持同步安装，避免并行负载下 gutter 状态抖动；录制快捷键测试在二次点击后等待焦点稳定。

## [1.5.1] - 2026-12-14

### 优化

- **大幅降低远程 SSH 打开文件与定义跳转延迟**：
  - 远端文件打开时不再在 UI 线程同步阻塞等待 `git show HEAD`，缓存未命中直接异步回填行内 diff base，消除每次打开/跳转约 200–250ms 的界面卡顿；
  - 远端文件树点击、快速打开与 LSP 定义/引用/实现跳转在后台协程完成 SFTP 预读后再切回 UI 安装文档，并带代数取消守卫防止快速连点乱序；
  - 新增单次 `Open + Fstat` 合并读取路径（`ReadWithInfo`），大文件（`>32 KiB`）与 `ReadAbs` 走 SFTP 并发分片读取，小文件避免 `WriteTo` 额外 `Fstat` RTT；
  - LSP 后台同步循环新增事件唤醒通道（0ms 响应 `Track`/`RequestSync`），为 `.clangd` 与 `compile_commands.json` 探测增加 10s 缓存（文件变更通知即时失效）；
  - 远端外部变更轮询间隔放宽至 5s，减少空闲期 SFTP 争抢。

### 修复

- **修复连续两次 `Ctrl+F` / `Ctrl+H` 无法关闭搜索框**：无论焦点在搜索框内还是编辑器正文，再次按 `Ctrl+F` 直接关闭搜索框；搜索模式下按 `Ctrl+H` 展开替换行，再按一次关闭，且关闭时复位替换状态（覆盖普通编辑、分屏副本、只读/外部文件与 Diff 视图）。
- **修复鼠标悬停在搜索框 / 跳行框上始终显示文本光标**：阻断编辑器 `PointerCursor` 向顶栏浮层泄漏，按控件语义区分输入框文本光标、按钮手型光标与面板/计数默认箭头光标。
- **修复中键点击 Tab 关闭按钮（`×`）不关闭 Tab**：补齐主窗口编辑组与独立编辑器窗口 Tab 关闭按钮的中键点击关闭行为。

## [1.4.0] - 2026-12-14

### 新增

- **CUDA 与 C++ 模板头文件完整支持（高亮 + LSP + 图标）**：
  - `.cu` / `.cuh` 启用 CUDA 语法高亮（继承完整 C++ 注释/括号/缩进并高亮 `__global__` / `__device__` / `__host__` / `__shared__` 等修饰符、`threadIdx` / `blockIdx` / `warpSize` 内置变量与 `dim3` / `float4` / `cudaStream_t` 等类型）；
  - `.tpp` / `.ipp` / `.inl` / `.ixx` / `.txx` / `.c++` / `.h++` 全面接入 clangd LSP（文档符号、定义跳转、悬停）、C++/CUDA 语法高亮（支持编辑器、Git Diff 与三方冲突视图）与 C++ 文件图标。
- **POSIX / SSH 自动择优新版 `clangd`**：未显式配置 `serverOverrides["clangd"]` 时，通过单次探针比较 `clangd`、`clangd-22..16` 与 `/usr/lib/llvm-*/bin/clangd` 的主版本号，自动选用最高版本（解决老旧发行版默认 `/usr/bin/clangd` 如 LLVM 14 与现代 `.clangd`/CUDA 不兼容的问题）。
- **受信任项目级 `serverOverrides`**：支持在受信任项目的 `.vsgo/settings.json` 中配置 `serverOverrides` 覆盖全局 LSP 命令路径，严格受项目信任门控。

### 修复

- **修复 CUDA 项目 `.clangd` 与 `build/compile_commands.json` 被覆盖的问题**：`prepareClangdDoc` 现解析 `.clangd`（`CompilationDatabase:` 与 `-x cuda`）并探测 `build/compile_commands.json`、识别 nvcc 的 `-x cu`；存在项目编译数据库时不再用裸命令覆写 `.cu`，`.cuh` 交由 clangd 自动从 `.cu` 推断，恢复完整符号解析、跨文件定义跳转与悬停。
- **修复 `clangd` 工作区根被子目录 `CMakeLists.txt` 截断**：`RootMarkers` 调整为 `.clangd` / `compile_commands.json` / `build/compile_commands.json` / `.git`，不再在多子目录 CMake 工程的子文件夹中分裂出独立 clangd 实例。
- **放宽冷启动悬停超时**：`lspHoverTimeout` 由 `1.5s` 调整为 `3s`，减少远端大 CUDA/C++ 文件首次构建 AST 时的悬停误超时。
- **修复粘性滚动顶栏遮挡 `Ctrl+F` 搜索框**：打开编辑器内查找（`Ctrl+F`）或跳行浮层时自动隐藏粘性滚动顶栏，关闭后立即恢复。

## [1.3.3] - 2026-12-14

### 修复

- **CUDA 源文件 LSP 覆盖补齐**：将 `.cuh` 的 clangd 编译命令覆盖（`-x cuda`、保留 `compile_commands.json` / `compile_flags.txt` 参数及 `--cuda-path` 推断）同步应用到 `.cu`，两种扩展行为一致。

## [1.3.2] - 2026-12-14

### 新增

- **CUDA 头文件 LSP 支持**：clangd 打开 `.cuh` 时自动注入 `-x cuda` 编译命令覆盖，保留 `compile_commands.json` / `compile_flags.txt` 中的原有参数，并在本地按 `CUDA_PATH` / `CUDA_HOME` / `CUDA_ROOT` 补充 `--cuda-path`。
- **SSH 文件夹浏览增强**：以远程根目录为浏览起点，目录切换时实时写回 `Remote folder`，支持从根目录逐级上翻，标题显示绝对路径并增加关闭按钮。
- **设置面板优化**：编辑器字体拆为主字体下拉 + 后备字体输入；移除分类数字徽标，在「已修改」过滤按钮和已修改设置行标题旁增加蓝点标识与提示。
- **界面细节**：面包屑同级符号菜单改为窗口内嵌样式并右对齐行号；新打开项目快捷方式追加到末尾，超出上限淘汰最旧项。

### 修复

- 系统明暗主题切换时窗口控制按钮未跟随的问题。
- 活动栏 Git 变更数徽标数字未垂直居中的问题。
- 项目快捷方式改为追加排序后，拖拽回归测试的前置断言同步修正。

## [1.3.0] - 2026-12-14

### 新增

- **命令补齐（107 → 147 条）与极简默认键**：
  - 新增文件/路径/诊断/编辑组命令：`Open File…`（`Cmd/Ctrl+O`）、`Copy Path`（`Shift+Alt+C`）、`Copy Relative Path`、`Reveal in OS File Manager`（`Cmd/Ctrl+Alt+R`）、`Go to Next/Previous Diagnostic`（`F8`/`Shift+F8`）、`Toggle Full Screen`（`F11`）、四向拆分与标签左右移动、按编号切换标签（`Alt+1..9`/`Alt+0`）与项目快捷方式（`Ctrl+Alt+1..4`）。
  - 新增 LSP 与编辑命令：`Quick Fix…`（`Cmd/Ctrl+.`）、`Go to Symbol in Workspace…`（`Cmd/Ctrl+T`）、`Format Selection`、`Show Hover`、Git 写操作命令组（Stage/Unstage 当前文件与全部、Commit 聚焦），以及 18 条常用文本/多光标编辑命令（行排序/去重/反转、大小写与命名风格转换、`Add Cursors to Line Ends` `Shift+Alt+I` 等）。
- **固定宽度滚动 Minimap**：升级为 80px 固定宽度滚动切片，每行圆角条带并过滤极短噪点条；注释行使用编辑器主题注释色（亮色绿/暗色绿）与代码行清晰区分，带最右侧自绘滚动条。
- **Sticky Scroll 吸顶滚动增强**：支持 `editorStickyScrollDepth`（1–3 层，folder 可覆盖），与标签栏无缝衔接且不遮挡 minimap。
- **Markdown 预览入口**：面包屑右侧提供一键预览与分栏预览，内置模式菜单支持 `pane` / `tab` / `side`（`markdownPreviewMode`）切换。
- **标签栏溢出导航**：支持鼠标滚轮横向滚动，标签溢出时右侧显示 `Show Open Editors` 列表菜单。
- **最近使用置顶**：命令面板与文件快速打开空查询时将最近使用项置顶显示（`Recently Used`）。
- **SCM 行数统计**：Staged 与 Changes 列表行新增每文件 `+n / -n` 变更行数。

### 变更

- **设置面板重塑与文案瘦身**：整宽搜索行、`User / Folder` 移至内容头、左栏分类计数与键盘导航、App Icon 缩略图与友好名；全部 35 条设置说明重写为 1 行简洁中文/英文，隐藏行内裸露 JSON key（改作标题 hover 提示）并去掉重复底栏说明。
- **快捷键面板重做**：`Command / Keybinding / Source` 三列对齐、按键胶囊、行内 hover `Reset / Remove` 图标按钮、键盘选中态高亮、底部 `Open JSON` 按钮，仅在存在异常配置时显示诊断警告。
- **SSH / 远程与多语言收口**：SSH/远程目录弹窗冗长说明移入输入框 placeholder；补齐快捷键页、侧栏与底栏标题/空态翻译（locale 增至 662 键）；去掉 Git 面板列表行与文字按钮的冗余悬浮提示。
- **依赖与文档**：升级 MyGo 至 `v1.0.0-beta.13`；刷新 README 封面图（展示 minimap 绿色注释与 sticky scroll）及功能截图。

### 修复

- 修复 Windows 大小写变体路径重复打开出两个独立标签的问题。
- 修复空编辑器欢迎页垂直居中导致顶部留白过多、标签栏悬停滚动条遮挡文字、Markdown 预览图标偏移与关闭预览后出现空白组等问题。

## [1.1.1] - 2026-12-14

### 新增

- **单文件打开**：`vsgo <file>` / 双击每次都有可见结果；路径去重改为 2s TTL，只压同一次启动的重复投递；文件不属于已打开项目、也不属于现有轻量窗口目录时，新开轻量窗口并置前。
- **分支创建/删除**：SCM 分支行右键 `New Branch from <name>…` / `Delete Branch…` / `Delete Remote Branch…`，标题行 `New Branch…`；未合并分支需二次 `Force Delete`，当前分支不可删。
- **更新控制**：默认手动检查；设置页自动检查/自动下载开关、`Last Checked`、`Check for Updates Now`；状态栏 `↑ vX.Y.Z` 角标；升级后首启提示 What's New。
- **sticky scroll**：`editorStickyScroll` 默认开，最多两层作用域钉在编辑区顶部，点击跳回；folder 可覆盖。
- **minimap**：`editorMinimap` 默认关，右侧 12px 按行聚合色块 + 视口框，点击/拖动跳转，<200 行或 <100px 自动隐藏。
- **面包屑同级菜单**：符号链尾 `▾` 列出同层兄弟符号（名称 + 行号），选中跳转。
- **快捷键页**：By Command / By Key 两视图、按键排序与 Unassigned、冲突标红、双视图搜索、Reset All。
- **搜索**：最近 20 条查询历史（↑/↓ 循环，设置页清除）；替换时每条结果显示 `− 原行 / + 新行` 预览；搜索与替换统一 RE2，非法正则行内报错。
- **界面字体**：`uiFontFamily` 选择菜单/侧栏/标签等界面字体，System default 为首项，不影响编辑器字体。

### 变更

- 设置页搜索框不再在打开时弹出 tooltip，快捷键移入 placeholder。
- README 全面重写，补充真实界面截图与开发/截图说明。

### 修复

- 同一终端反复打开同一文件只有第一次生效。
- 跨目录单文件启动只提示 “outside editor window folder” 而不开窗。

## [1.1.0] - 2026-12-13

### 新增

- **标题栏项目快捷标签**：胶囊是持久的项目快捷方式（`projectShortcuts` 存入设置，所有窗口同一顺序、位置固定）；`+` 选择本地文件夹或 SSH 后自动固定，也可从最近项目里加。点击未打开的标签在当前窗口打开、已打开的标签跳到它所在的窗口；右键 `Remove from Shortcuts` 移除。关闭项目后标签保留，点一下即可重开。
- **标签拖动排序**：按住项目标签左右拖动，出现强调色插入线，松手后新顺序写回设置并同步到所有窗口。
- **文件树展开动画**：资源管理器项目行与目录的展开箭头改为旋转图标（120ms EaseOut，遵循系统的 reduce-motion），展开/折叠不再是瞬间跳变。

### 变更

- **标题栏项目胶囊统一为全局快捷方式行**：每个窗口显示同一组、同一顺序的项目标签；点击本窗口的项目即切换，点击别的窗口的项目直接聚焦那个窗口，不再有“变灰的第二段”。
- **一个窗口只承载一个项目**：打开另一个项目会先落定（有未保存文档时照常确认）并关闭当前项目；会话恢复每窗只取上次使用的那个项目。项目胶囊右键去掉 Move Project to New Window / Close Other Projects。
- **标题栏中间只显示当前文件名**（`file.ts - vsgo`），不再重复项目名；远程会话的打开文件夹入口改成地球图标 + `Open Remote`，与 `Local`、`Trust` 并列。
- **Settings 与主题切换移到活动栏底部**：标题栏右侧只留 Open Remote / Local / Trust / New Window / Commands，少一排重复按钮。
- **SCM 侧栏布局**：获取 / 拉取 / 推送从分支行下方移到提交卡片底部，分支行只留分支名与 ahead/behind。
- **设置面板收紧**：删除重复与自指的悬停气泡（只在文本真被截断时提示），页头、行距、滚动留白统一，搜索无结果时回显查询并提供 Clear Search。
- **同一个 picker 命令按两次即打开再关闭**（`Ctrl+P`、`Ctrl+Shift+P`、最近项目、行跳转、符号等），不同命令仍切换模式。
- 窄窗（`<900px`）项目折叠入口与 Open Projects 面板改用这同一份全局列表。

### 修复

- **资源管理器文件夹点击**：一次点击就是一次展开/折叠，双击为两次切换，不再出现“瞬间打开又关闭”；箭头点击补齐多选剪枝、watcher 与会话保存。
- **快捷标签位置**：重新打开同一项目不再把它挤到队首，已有标签原地更新。

## [1.0.0] - 2026-12-12

### 新增

- **中文界面（en 源 + zh-Hans）**：454 条消息覆盖命令、设置、状态栏、picker、toast、对话框与错误提示；`locale` 设置切换即时生效，缺键回退英文。
- **文件关联与深链**：安装器注册 24 组/53 个源码与文本扩展；资源管理器双击文件进入 VSGO。`vsgo://open?path=…&line=…&col=…` 与 `vsgo://open?project=…` 支持 CLI、第二实例与协议唤起。
- **签名自动更新**：Ed25519 签名更新、启动后台检查与命令面板 `Check for Updates`；release 工作流上传更新归档、delta 与 manifest。
- **远程回收站**：SSH 远程删除优先 `gio trash` / `trash-put`，不可用时显式确认永久删除；失败保留文件并恢复 watcher。
- **可访问性**：图标控件补齐 Label、活动栏/侧栏/编辑区/标签栏语义 landmark，屏幕阅读器播报 toast 与加载状态。
- **操作诊断与错误中心**：Git/SSH/Search/LSP 记录耗时、取消、失败阶段与限流摘要，支持复制完整上下文与导出错误。
- **文件树进阶**：多选批量删除（一次确认、失败汇总）、拖拽移动（复用 rename/rekey/watch 链）、紧凑单链目录与长路径层次。
- **编辑器与搜索**：冲突文件只读三方 diff、搜索预览分屏、Replace All 逐文件反馈与取消、提交卡片 diff 统计、`file:line[:col]` 启动定位。
- **UI 体验**：loading/empty/offline 三态统一、窗口密度（comfortable/compact）、窄窗布局、picker 焦点环、LSP 交互短超时与过期结果丢弃。
- **发布工程**：帧率预算确定性门禁（`ui.Tester.Stats` 计数）、benchmark 基线与测试分片。

### 修复与加固

- Windows 设置原子写 rename 有界重试；后台只读 Git 使用 `--no-optional-locks`。
- 生命周期 ctx 链（App → bundle → 请求）统一取消；删除/放弃/失败恢复 watch 快照。
- Git/SSH 诊断、SSH 探测取消、自动重连退避、keepalive 断线链路与 sk 钥匙诊断。
- 跨平台测试：Linux `-race` 全绿，本地 Windows 4 片 850 测试通过。

## [0.8.0] - 2026-12-11

### 新增

- **分屏双窗格与 Markdown 标签页预览**：左右双编辑器窗格共享标签栏（`Cmd/Ctrl+\` 开关、焦点路由统一、窄窗 `<900px` 自动单窗格、会话与项目束快照持久化）；Markdown 支持独立预览标签页（`Open Preview in New Tab`），`Ctrl+W` 优先关闭预览标签。
- **Trust Mode 安全边界（策略 A）**：本机显式打开默认受信并持久化标记，启动恢复与一切 SSH 远程打开默认受限；受限仅关闭三道门（不启 LSP、不加载 `.vsgo/settings.json`、禁止 Git 写命令），编辑/保存/搜索/文件树照常可用；标题栏新增 Trust 按钮与受限提示，受限 Toast 附带 `Trust Project` 一键操作按钮。
- **保存前外部变更保护**：保存脏文档前比对磁盘快照与基线内容，发现外部修改或删除时弹出三分支确认（覆盖 / 重载 / 另存为 / 取消），避免静默覆盖。
- **编辑器命令组与快捷键补齐**：快捷键设置页纳入框架全部 125 条编辑器命令（支持首键录制、重置与冲突分级提示）；修复重置快捷键破坏默认键的问题。
- **应用图标运行时切换**：设置外观页支持 11 款候选图标实时切换窗口/任务栏图标并持久化。
- **多窗口编排骨架**：新增 `Open New Window` 命令与窗口编排器，跨窗汇总退出确认，第二实例转发精确路由到活跃窗口。
- **日常体验打磨**：标签栏横向滚动、右键新增「Close to the Right / Close Saved」及对应命令；状态栏语言项可点击切换语言模式；Errors 面板支持悬浮完整提示、单条复制与 Copy All；Problems 面板新增 All / Errors / Warnings 过滤；文件树右键新增「Find in Folder…」与搜索结果单文件替换；SCM 新增 Stage All / Unstage All、多行提交输入框（`Cmd/Ctrl+Enter` 提交）与可滚动 Hunks；快速打开改用限深限量可取消 `WalkAllCtx`。
- **架构与契约文档**：新增 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 与 [docs/CONTRACTS.md](docs/CONTRACTS.md)，抽离独立的纯标准库 `internal/settings` 包并完成全仓模块化拆分与注释精简。

### 加固与修复

- **生命周期与崩溃安全**：关窗前先同步落盘会话与设置且保留 `OpenProjects`/`ActiveProject`；退出确认扫描所有常驻/停放项目束中的脏文档；背景 goroutine panic 经 `bg.SetPanicHandler` 落盘崩溃日志，下次启动弹带 `Open Crash Log` 按钮的提示；未信任项目保存直接跳过 LSP 保存链避免卡顿。
- **并发、编码与替换**：`buffers.Manager` 改用 `RWMutex`（不持锁跨 I/O），导出 `DecodeText`/`EncodeText`；全文替换严格遵守大小写与整词开关并保留 GBK/UTF-16/BOM/CRLF，自动跳过不可解码文件；`Local`/`SSH` 删除操作硬拒根路径与逃逸路径；CI 开启 Ubuntu `go test -race`（零数据竞争）与发布工作流 `verify` 门禁及三平台 `SHA256SUMS`。
- **UI 响应流畅度**：多项目胶囊、分屏区、侧栏/底栏与设置/快捷键面板全面改用细粒度 `DynamicOn` 与单挂载外壳，消除缩放重挂与输入失焦；Git base/目录监视/远端文件夹设置/符号刷新全面异步化，Mermaid 与图片缓存设上限并随关标签释放；双击固定浮动标签改为确定性按压手势。
- **LSP / SSH / Git 后端可靠性**：LSP 支持可取消强杀、指数退避与 2 分钟 5 次熔断、60s 负 `LookPath` 缓存、字符串 RPC ID、64 MiB 帧上限与 Full/Incremental/None 同步；SSH 补齐原子 `ConnState`、保活断线即时回调与先拨号再采样重连（防丢脏编辑）、IPv6、`KeyboardInteractive`、哈希 `known_hosts` 移除与符号链接目录；Git 写操作可取消、60s 网络超时、`Status.Err` 与 `NotRepo` 分离、安全参数分级（保留受信仓库 hooks 与 HTTPS 凭据助手）及 Windows 8.3 短路径兼容。

## [0.6.0] - 2026-12-10

### 新增

- **多项目常驻与标题栏胶囊（批次14–16，T-0059/T-0061）**：多个项目可同时开着，标题栏以项目胶囊切换（单项目时标题栏不变；多项目按窗口宽度自适应：全名胶囊（脏点/远程地球标/活动态浮起）、紧凑胶囊、窄窗单胶囊 `[n ▾]` 点开列表卡（激活/关闭/新增）；`[+]` 新增项目选择器（本地文件夹/SSH），远程活动项目保留显式 Open Local Folder 钮；Ctrl+Alt+1~4 直达第 N 个项目。每个项目是常驻对象：切走只是停放（未保存文本、光标、搜索、Git、文件树展开状态都在束内保留，切回原样），不重开不重拨；驻留上限 4 个（LRU 超限淘汰干净项目优先、脏的需确认，拒绝则软超限）；启动只恢复活动项目，其余是惰性存根按需冷启；打开列表与活动项目持久化（多窗口写入按 key 并集合并）。数据安全定版：冷入口切项目不再弹确认（停放保留文本），确认只留在销毁路径（远程换根目录、关束、淘汰、Close Remote），拒绝则整段切换不动。
- **LSP 导航与协议面（批次19，T-0036）**：新增 Go to Type Definition、Go to Implementation（Cmd+F12）、Go to Source Definition 三条跳转命令（解析服务器 provider 能力，不支持时提示）；诊断错误码保留到 Problems 面板（`消息 [code] (来源)` 格式）；`workspace/configuration` 按 section 应答（用户设置全图 + 文件夹自定义段 + 白名单覆盖合并），设置保存后通知服务器刷新；本地文件变更经 watcher 通知语言服务器（didChangeWatchedFiles；远程随远程 watcher 后续）。
- **stash 四动作（批次20，T-0019 余项）**：命令面板新增 Git: Stash Changes（仅跟踪文件的 `stash push`）、Git: Apply Stash…、Git: Pop Stash…、Git: Drop Stash…，后三者从存档条目列表中选取执行，空存档时提示；动作完成后自动刷新 Source Control 状态。
- **标签三件套（批次20，T-0040 收尾）**：Ctrl+Tab / Ctrl+Shift+Tab 按标签栏顺序环绕切标签（<2 个标签无操作）；Ctrl+Shift+T 重开刚关闭的标签（关闭栈封顶 20、切项目清栈、文件已删自动跳到更早条目）；Save As（Cmd+Shift+S）：本地弹系统另存对话框、远程用应用内输入，内容以原编码/BOM/换行格式写到新路径，当前标签重定向（老文件不动），语言按新后缀重判并重挂 LSP，目标已存在时确认覆盖，项目外目标拒绝。
- **snippet 补全与保存链（批次18，T-0034/T-0035）**：带占位符的补全（InsertTextFormat=2）正确映射为可跳位 snippet；新增 Organize Imports（Shift+Alt+O）与 Fix All 命令；设置新增保存链三开关（formatOnSave / organizeImportsOnSave / fixAllOnSave，文件夹 `.vsgo/settings.json` 可覆盖，任一步失败保底普通保存、绝不丢文件）。
- **项目外文件只读打开（批次17，T-0032③）**：跳转落点在项目目录外时以只读方式打开（绝对路径标签，禁止保存，不进会话/搜索/外部变更监测）。
- **Blame 行尾标注（批次17，T-0063）**：对文件跑 blame 后，每行末尾就地显示作者 · 相对时间 · 提交标题；关面板、编辑文件、切走都会自动清掉。
- **面包屑符号链（批次17，T-0063）**：面包屑在路径后追加光标所在符号的层级链（外层 › 内层），点符号名跳到符号开头；移出符号范围自动消失，不支持大纲的语言只显示路径。
- **语言手动覆盖（批次17，T-0037）**：文件树右键文件可手动改判语言（顶部显示当前模式如 `Language: Auto (Go)`，可选 Auto Detect/Plain Text/各语言），已打开文件立即换语法并重挂 LSP，选择按文件持久化到会话；默认仍按扩展名后缀识别。
- **打开最近项目（批次15，T-0060）**：命令面板新增 Open Recent Project…（可搜索的最近项目选择器）；对已打开根目录的重复打开直接聚焦不重拨；SSH 会话按解析后身份（主机/端口/用户/远端绝对根）去重。

- **远程断线自动重连（批次22，T-0021 T6）**：SSH 连接丢失被检测到后自动退避重拨（1/2/4/8/16/30 秒、至多 6 次，仅限无密码的已存主机——密码不落盘、无法自动重拨），手动主动断开不会误触发；重连成功保留未保存的编辑，次数耗尽后停在断开状态并提示用横幅按钮手动重连。
- **标题栏对齐打磨（批次23，T-0068）**：应用图标与下方活动栏图标列同心对齐；多项目胶囊间距拉开更好扫读；远程会话的「Open Local Folder…」改为右侧图标按钮（窄窗下也不折叠，保证随时能回本地）。
- **Commit 弹窗点外关闭（批次23，T-0069）**：点击 commit 详情卡片外的任意位置即关闭弹窗（与 picker 同款外点语义，Esc 与切视图关闭保留）。
- **标签浮动规则统一（批次24，T-0071）**：单击打开 = 浮动预览（复用现有浮动标签、优先覆盖），双击打开 = 固定标签，单击标签只切换不改变浮动状态，编辑浮动标签内容即固定；Ctrl+P 与各类跳转落点同样走浮动复用（目标已固定时不降级，脏浮动被替换前先固定保留）。

### 修复

- **打开文件时编辑器文字横跳（批次21）**：本地打开文件时，行号槽要等 git 底图异步到达后才变宽、全部文字随之右跳一次；改为本地同步安装底图（远程保持异步），已跟踪文件打开零跳。未跟踪文件无此问题（没有增删标记槽）。

## [0.5.0] - 2026-12-10

### 新增

- **单实例启动与参数转交（批次10，T-0057）**：再次启动 vsgo 不再多开窗口——带目录/文件路径启动会把路径转交给已运行实例打开，无参数启动只聚焦已有窗口；显式启动（-project/位置参数）优先于上次会话恢复，不会被启动恢复覆盖（顺带修复原恢复逻辑可能吞掉显式启动项目的问题）。逃生口 `VSGO_NEW_INSTANCE=1` 可强制第二实例，截图模式自动跳过单实例锁。
- **设置轻量合并层（批次11，T-0058）**：保存设置改为合并写入——只把本实例改过的键拼进磁盘最新内容，两个实例先后改不同设置不再互相覆盖，手改设置文件也不会被下一次保存冲掉；最近项目列表双边变更时按并集合并（去重、最新优先、截断 8 条），会话按项目、SSH 主机覆盖按主机逐条合并；磁盘为更高 schema 版本时拒绝写入并提示，不会降级覆盖新版文件。
- **快捷键统一命令模型（批次10–12，B1–B3）**：注册表成为键位单一来源（结构化默认键，展示文案统一生成），编辑器菜单/命令面板/设置页共用一套键位数据，消除手写镜像漂移；`keybindings.json` 升级为行级模型——多和弦解析、行分类计数（when/args/未知命令等未识别行原样保留不生效）、`editor.*` 命令分流翻译为编辑器绑定（含两段和弦真实生效）、保格式行级写回、即时墓碑重注册（改键即时生效不用重启）；新增快捷键设置独立页（命令面板「Open Keyboard Shortcuts」或设置页 Window 分类进入）：搜索过滤、键位录制改键、来源标记（默认/用户/已解绑）、冲突警告与说明、重置恢复默认，页脚标注路径与未识别行计数。原「打开 keybindings.json 文件」入口平移为独立命令（Open Keyboard Shortcuts (JSON)）。
- **高频快捷键补齐（批次11）**：Ctrl+W 关闭当前标签、Ctrl+G 跳行、Ctrl+B 侧栏开关获得默认键位，新增 Save All 命令（命令面板可达）。
- **文本编码与 EOL 保护（批次12，T-0038）**：文件按 BOM/严格 UTF-8/GBK（round-trip 逐字节校验才认）/Windows-1252 判定链解码，内部统一 LF，保存按原编码、BOM 与原换行格式（CRLF/LF）写回——GBK 中文旧文件不再乱码被污染写回，UTF-16 文件不再打开即报二进制错误；状态栏编码项显示真实编码与换行（如 `UTF-16 LE BOM · CRLF`），不再写死 UTF-8。
- **仓库结构整理（批次13，行为不变）**：view.go/app.go 按区域拆分（标题栏/SCM/状态栏/项目/会话/编辑器接线独立成文件）、键位模型层独立成文件、删除一处编码状态镜像字段；旧 `loadKeybindings` 兼容包装确认无生产调用后折叠删除。

### 修复

- **远程/本地项目切换后 watch 提示风暴**：切换项目时旧项目的展开文件夹被残留到新项目并对不存在路径反复加监视、每轮轮询弹一条，导致窗口底部不断弹「watch … GetFileAttributes」提示。修复：切项目清空展开集并按新项目会话恢复、剪除磁盘上不存在的展开目录、加监视失败负缓存不再无限重试。
- **快捷键重置语义**：原重置实现对有默认键的命令追加解绑行，效果是「无绑定」而非恢复默认；改为仅删除用户行即回落默认键行为。
- **后台 git 调用生命周期**：状态刷新等后台 git 读取改用项目生命周期上下文（项目切换/拆除即取消子进程），消除拆除后迟到回调访问已释放缓冲的竞态（此前在 Windows 上被关闭远程项目流程的 CI 压测暴露为崩溃）。

## [0.3.0] - 2026-12-10

### 新增

- **定义/引用落点标签（T-0032①）**：落点行改为 `basename:行[:列]` + 目录副标签（项目内相对目录、项目外绝对目录）双色两段渲染，并按 (path,行,列) 去重，同行多落点与引用结果带列号。
- **浮层全局 Esc（T-0032②）**：picker 与设置面板挂框架 `OverlayShortcut(0, KeyEscape)`，焦点离开 Filter/搜索框（如在编辑器、文件树）时按 Esc 也能关闭并回编辑器焦点。
- **Explorer 工具条改版（T-0033）**：删除整排文字按钮，改为项目名行右侧 hover 图标钮（新建文件、新建文件夹、刷新、折叠全部，带完整文案 tooltip）；Reveal 不再占标题行，仍可经命令面板「File: Reveal in Explorer」使用。
- **Explorer 项目行（批次 6）**：整行（chevron + 名称）同属一个切换按钮，点名称即可折叠/展开（项目行保持纯文字，不放应用图标）；标题栏与欢迎页的默认「vsgo」字样换为应用图标。
- **SCM 直观化（批次 6）**：Stage/Unstage/Discard 改为变更行右侧的行内动作（+ / − / ↩，带完整文案 tooltip），底部仅留选区与 Blame；commit 行去掉日期列（tooltip 保留短哈希·作者·日期），标题不再被挤截断。
- **Commit 详情弹窗重排（批次 6）**：解析 stat 文本呈现标题、哈希·作者·日期元信息、总计行与带状态字母的文件列表（点击进 diff），不再整坨原始文本加重复文件行；卡片高度随文件数、Esc 可关、下移避开面包屑；picker 卡片同样下移避开路径行。
- **图片/二进制打开类型扩容（批次 6）**：图片新增 ico/tif/tiff/avif/heic/heif/jfif/jxl/qoi；常见二进制（pdf/压缩包/可执行文件/媒体/字体等）改为只读占位预览（文件名 + 大小），不再打开报错或被当文本编辑。
- **Mermaid 渲染（批次 6）**：Markdown 预览中的 mermaid 代码围栏经 pele-go（Obsidian Pele 的纯 Go 移植）就地渲染为 SVG 图，主题色随深浅替换，解析失败回落源码与错误信息。
- **设置体系地基（批次 7，T-0039）**：设置改为 schema 单表驱动（15 个用户偏好全覆盖、文件夹白名单查表判定）；Prefs/State 拆为 `settings.json` + `state.json` 双文件（schemaVersion→3，旧单文件自动迁移兼容）；外部编辑设置文件经 fsnotify 实时生效（自写回声抑制、坏 JSON 保持旧值）；文件夹级设置可在面板内按「用户/文件夹」范围切换编辑，写入自动路由到对应文件（远程项目写远程机的 `.vsgo/settings.json`），reset 在文件夹范围为「继承」删键。
- **字体与显示设置（批次 7）**：新增编辑器字体族（系统等宽枚举下拉 + 自定义文本，含 monospace 兜底防缺字回落）、字重、行高、OpenType 特性、列标尺（columnGuides，可由文件夹设置覆盖），diff 视图同步字体与行高；另有 Mermaid 预览开关、启动恢复上次项目开关、退出前确认开关、SCM 历史全部分支开关、Zoom 面板步进、打开设置/快捷键/文件夹设置文件三命令（用户文件经系统文件管理器定位），以及会话恢复补上光标位置与首行滚动。顺带修复关窗直接丢弃未保存文档的问题：关窗时脏文档先走既有确认流程。

- **标题栏高频按钮（批次 8，T-0046）**：标题栏右侧新增 Commands / Settings / Theme 三个扁平图标按钮（窄窗自动收起），左侧打开文件夹/连接 SSH 改为图标+文案的扁平钮；远程会话时标题栏另有「Open Local Folder…」钮直接返回本地。
- **边栏与底栏可拖（批次 8，T-0047/T-0048）**：边栏宽度钳制 160–600 并可双击分界复位 264；底部面板（Problems/Errors/Blame）总高可拖拽调整并持久化（多面板同开时共享总高）。
- **状态栏可点项（批次 8，T-0049）**：分支项点击进源代码管理视图、Ln/Col 点击打开跳行、LSP 状态（按当前文档语言从服务器回调派生）点击打开对应面板。
- **扩展名补齐（批次 9，T-0051）**：`.cu/.cuh/.hxx` 接 clangd（cpp 语言模式）、`.pyi` 接 Python 链、`.mts/.cts` 接 TypeScript 链，图标与文本/二进制分类同步（`.cu/.cuh` 语法高亮仍为框架缺口，LSP 诊断/跳转链路可达）。
- **SSH 连接面板两段式（批次 9，T-0052）**：默认先显示最近主机 + OpenSSH config 列表，点选预填进详细表单（仍不自动连接），「Custom…」详细配置入口在列表底部；没有任何已存主机时打开直达表单、没有表单被默认展开遮住列表。
- **分界线握把（批次 9 续）**：边栏与底部面板的分界缝中央有 hover 才现形的小药丸握把，可直接按住拖拽调整宽度/高度，双击复位默认值。

### 修复

- **Commit 详情弹窗残留（T-0042）**：弹窗与活动视图/当前项目绑定，离开源代码管理视图或切换项目时自动关闭，在途查询返回晚了也不会复活旧卡。
- **搜索状态钮悬停态（T-0043）**：Aa/ab/.* 开启状态下悬停不再被灰色洗掉而误读为关闭。
- **文件树展开（T-0054）**：点文件夹整行（图标/名称）即可展开/收起，不再只有左侧箭头区域可点；已选中的文件夹再点也能收起。
- **Picker 点框外关闭（T-0055）**：命令面板/快速打开等浮层点卡片外任意位置自动关闭。
- **远程文件夹浏览器（T-0056）**：列表改限高滚动 + 文件夹图标行 + 普通目录优先排序（隐藏目录靠后），底部操作按钮不再被长列表顶出窗口；Esc 任意焦点可关。

## [0.2.0] - 2026-12-09

首个公开版本：本地 + SSH 远程工作区、LSP、Git 与完整基础体验（批次 1-3 与 OpenSSH 配置导入），其后批次 4（watcher/blame/窄窗/产品化）与 Open Folder 上下文感知、OpenSSH 导入、应用图标 A3 亦在本版。

### 新增（并行批次 1：T-0016 / T-0017 / T-0022 / T-0024 / T-0026）

- **命令面板（Ctrl+Shift+P）与命令注册表**：19 条命令（打开文件夹、视图切换、
  定义/引用、重命名、格式化、保存、主题循环、缩放等，VS Code 风格 ID）；Ctrl+P
  输入 `>` 进命令模式。picker 补默认选中、↑↓/PageUp/PageDown、结果计数与空态。
- **keybindings.json**：支持 VS Code 格式的单和弦重绑（`when`/多和弦/`args`
  目前只解析跳过），文件缺省与设置同目录，`VSGO_KEYBINDINGS` 可覆盖路径。
- **问题面板（Ctrl+Shift+M）**：诊断按文件分组、错误/警告着色，点击条目跳转到
  对应行列；状态栏诊断计数可点击开关面板。
- **编辑器菜单显性化**：右键菜单补查找/替换/定义/引用/自动换行等已有能力；
  自动换行与 TabSize 持久化到设置文件。
- **SSH 连接更可信**：主机密钥改为严格校验，未知主机显示指纹确认后写入
  `known_hosts`（密钥变化显示新旧指纹对比）；`~/.ssh/config` 别名可直接解析
  （HostName/User/端口/IdentityFile）；Connect 按钮不再被编辑区裁切。

### 新增（Orca 批次 2：T-0018 / T-0019 / T-0020 / T-0025 / T-0028 / T-0029）

- **远程会话状态机**：连接状态（connecting/connected/disconnected/reconnecting）、
  状态栏常驻 SSH host 标识（不被 LSP 文本覆盖）、Disconnect/Reconnect 命令、
  断线横幅（保留编辑器与未保存修改）、SSH keepalive 探针；密码会话重连改为
  预填面板提示重填，绝不静默假装成功。
- **设置面板（Ctrl+,）**：搜索过滤、主题循环、自动换行、Tab 大小、缩放重置、
  侧栏显隐，每行可重置；设置文件新增 `schemaVersion`（当前 2，旧文件容错迁移）；
  项目根 `.vsgo/settings.json` 可做文件夹级覆盖（主题/自动换行/Tab，经 Transport
  读取，远程项目同样生效）。
- **搜索增强**：请求代际守卫（旧结果不覆盖新结果）、include/exclude 过滤、
  命中词高亮、未保存缓冲走内存匹配、2000 条上限提示、查询框 ↑↓/Enter/Esc 键盘流。
- **Quick Open 补全**：`@` 符号搜索、`:` 跳行、文件图标与目录弱色双行、
  会话内最近文件前置。
- **Git 深度与页面细节**：分支切换、Fetch/Pull/Push、ahead/behind、提交历史
  （COMMITS 列表+show 摘要小卡片）；SCM 分组细分为 Staged/Changes/Untracked，
  状态字母徽标、basename 优先的路径行、无选中时动作按钮禁用；Explorer 工具栏
  （新建文件/文件夹、刷新、折叠全部）、可点项目折叠、git 状态字母与目录圆点、
  ignored 文件变淡；活动栏 SCM 计数 badge。

### 新增（Orca 批次 3：T-0019 / T-0020 / T-0022 / T-0024 / T-0030 等余项）

- **SSH 连接面板**：最近主机一键填充、身份文件原生对话框选择、远程目录
  浏览定位根目录、各字段 Enter 提交、连接中进度与真取消（context 拨号）；
  新增 Close Remote 命令（脏文档确认后回欢迎页并清自动重连目标）；
  面板另可从 OpenSSH 配置导入主机列表点选（实时读取 `~/.ssh/config`，
  `Include` 一并跟随）。
- **Git 深度其二**：提交历史可下钻到该提交的 parent-vs-commit diff；
  文件级 hunk 可单独 Stage/Revert；合并冲突独立成分组。
- **编辑器视图**：图片文件预览标签（png/jpeg/gif/svg，webp/bmp 占位）；
  Markdown 预览切换；面包屑可点击（目录填 picker 前缀、文件名进符号模式）；
  Reveal in Explorer；Alt+Z 与自动换行持久化设置同步；本地删除进系统回收站。
- **搜索与状态**：正则模式替换 All（RE2、分组展开、一步撤销、非法正则拒写）；
  持久错误中心（失败 toast 留痕、状态栏计数、面板可清）；编辑器字号设置；
  恢复主要控件的键盘焦点环；picker 加载中状态。

### 修复

- staticcheck 存量 4 条清零（重复 import、未用变量/字段），CI 改为硬门禁。

### 工程护栏（T-0015）

- 新增 README / LICENSE（MIT）/ CONTRIBUTING / AGENTS.md 与 PR 模板。
- 新增 CI：Windows / Ubuntu / macOS 三平台并行跑 gofmt 检查、`go vet ./...`、
  `go tool mygo vet .`、staticcheck、`go test ./...`。
- staticcheck 以 `go tool` directive 固定（`honnef.co/go/tools` v0.8.2）。
- `internal/app/settings.go` 不再在生产代码中 import `testing`：改由同包
  `_test.go` 的 init 置位 `underTest`，并以可执行文件名后缀兜检其他包的
  测试二进制（根包 `main_test.go`）。测试仍可通过 `VSGO_SETTINGS` 隔离，且
  已验证测试前后真实 `settings.json` 的 hash 不变。
- 发布标识定为 `io.github.wurenrumian.vsgo`，随首个公开版 0.2.0 一并确定；
  首发前仓库的 `testing` 导入问题已修（见上条），设置隔离机制不变。

## [0.1.0] - 2026-12-09

首个可运行版本：原生 MyGo 代码编辑器。

### 新增

- **本地工作区（M1–M2）**：Transport 接口（本地文件系统实现）、文件树、
  打开/保存/标签页；Ctrl+P 模糊文件查找、跳转栈、定义/引用落点选择多结果 picker。
- **本地 Git**：porcelain v2 状态表、分支、变更 base 与 diff 查看。
- **本地 LSP（M2）**：gopls 进程管理、增量同步、UTF-16↔UTF-8 转换、诊断 /
  悬停 / 补全 / 定义 / 引用；服务器回退链、格式化（Shift+Alt+F）、重命名（F2）、
  大纲（Ctrl+Shift+O）、查找引用（Shift+F12）。
- **活动栏三视图（VS Code 式补齐）**：资源管理器、搜索、源代码管理。
  终端已明确决定不做。
- **SSH 传输（M3）**：SSH 连接与 agent / 密钥 / 密码认证、known_hosts、
  SFTP 操作、远程 Exec、路径与 URI 换算、连接对话框 UI；进程内 SSH 测试
  服务器覆盖文件操作 + 远程 gopls 诊断链路。
- **UI 精修（T-0012）**：自定义 Dark Modern / Light Modern 双主题（跟随系统、
  活动栏底部一键切换、`VSGO_THEME` 强制）、扁平无描边标签/标题栏按钮、
  居中截断标题、SVG 线性图标、22px 树行、面包屑、经典 VS Code token 配色；
  明暗双截图回归（`VSGO_SHOT`）。
- **基础回环打磨（T-0013/T-0014）**：Windows 子进程抑制控制台闪窗
  （`procutil` CREATE_NO_WINDOW）、gopls 单飞锁防重复启动、未跟踪文件 diff、
  持久化（主题/侧栏宽/最近项目/上次项目启动恢复/SSH 无密码档案/按项目 session
  恢复，原子写 + 防抖）、搜索自动弹出 + 250ms 防抖 + Replace All、Git 面板
  Staged Changes/Changes 分组与 Stage/Unstage/Discard。

### 已知限制

- 远程会话的断线重连与连接状态 UI、GUI 连接面板对真实主机的手动联调未做（T-0007）。
- 命令面板本体（Ctrl+Shift+P）与 `keybindings.json` 未做（T-0016）。
