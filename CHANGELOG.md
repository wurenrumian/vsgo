# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/) 格式，版本号见
`mygo.json` 的 `version`。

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
