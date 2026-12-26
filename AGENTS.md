# AGENTS.md — 仓库地图与硬约束

给在本仓库工作的 agent / 贡献者：先读这里，再读代码。

## 仓库地图

| 路径 | 职责 |
|---|---|
| `main.go` | 入口：建窗口（隐藏标题栏、经典 VS Code 标题栏自绘）、`VSGO_PROJECT` 启动打开项目、崩溃日志与 panic handler 接线。 |
| `internal/app` | 编辑器外壳：窗口信号、按域拆分的视图/编辑/Git/SSH/设置 UI、命令接线、主题与图标（详见 `docs/ARCHITECTURE.md`）。 |
| `internal/settings` | 独立设置存储/合并层：数据模型、规范化、原子分区读写（`settings.json`/`state.json`）、3-way 合并与自写哈希抑制。 |
| `internal/keybindings` | 独立键位纯逻辑层：`keybindings.json` 条目模型、保格式数组读写、按键 token 解析与冲突分类。 |
| `internal/langid` | 扩展名 → LSP languageID 纯映射；`buffers` 与 `lsp` 共用，避免横向依赖。 |
| `internal/locales` | 多语言消息目录（`en.json`/`zh-Hans.json` 及 `mygo generate` 生成的强类型访问器 `catalog_gen.go`）。 |
| `internal/lsp` | LSP 管理：服务器进程拉起/熔断与回退链、JSON-RPC、文档同步（Full/Incremental）、UTF-16↔UTF-8 位置换算、诊断/悬停/补全/定义/引用/格式化/重命名/大纲。 |
| `internal/gitsvc` | Git：对"项目所在机器"（本地或远程）执行 git，porcelain v2 状态解析、分支、stage/unstage/discard、commit、stash、blame/history、hunk 与 diff base。 |
| `internal/transport` | 传输抽象："项目文件所在机器"。本地实现走 os/exec，SSH 实现走 SFTP + Exec（agent/密钥/密码/keyboard-interactive、known_hosts、保活与原子 `ConnState`）。其上层只见相对路径 + 正斜杠。 |
| `internal/workspace` | 项目模型：Transport + 惰加载目录列表与限深限量 `WalkAllCtx`，喂文件树与快速打开。 |
| `internal/buffers` | 打开的文档：RWMutex 保护的相对路径→`Doc` 映射、编码/BOM/CRLF 读写、外部变更检测。 |
| `internal/bg` | 后台任务基础设施：`bg.Go` 统一 panic 恢复与崩溃日志回调、`bg.Gen`/`Ticket` 代数守卫。 |
| `internal/launch` | 启动纯逻辑：CLI 旗标解析、`:line[:col]` 路径分类、`vsgo://` 深链与跨通道打开去重。 |
| `internal/procutil` | 子进程启动（主要是 Windows）：CREATE_NO_WINDOW + HideWindow，防 gopls/git/rg 闪控制台窗。 |
| `tools/testshard` / `tools/releasecheck` | 测试多进程分片器（Windows CI 与本地 app 全量）与发布资产/SHA-256/更新清单门禁校验工具。 |

构建配置：`mygo.json`（name/identifier/version/out）。identifier 为
`io.github.wurenrumian.vsgo`；`main.go` 通过 `//go:embed mygo.json` 读取版本号。

## 硬约束（不要违反，改动先确认）

1. **不做终端**。产品决策：VSGO 没有内置终端，要跑命令用系统终端/远程通道。
2. **经典 VS Code 式 UI**：活动栏 + 侧栏 + 编辑区 + 状态栏的经典布局，
   扁平无描边标签/标题栏按钮；不要改成新式卡片页风格。
3. **分隔只靠背景色，不画线**：面板之间用背景色差与 `Gap(0)` 分隔，
   不要加 border/分割线。卡片用圆角。
4. **`tmp/` 是过程记忆，不进 git**：`tmp/` 已在 `.gitignore`，规划/实验/状态写那里；
   结论沉淀到正式文档。不要把 tmp 内容提交进仓库。
5. **标准构建路径**：`go tool mygo build`，产物在 `build\windows-amd64\vsgo.exe`
   （macOS 为 .app/.dmg）。构建产物目录已 gitignore，不要提交。
6. **Fill + margin 右溢坑**：需要右间距时用父容器的 Padding，不要给
   `Fill` 元素加 margin（会溢出窗口右缘）。历史踩坑，优先复用已有模式。
7. **测试绝不读写真实设置**：测试走 `VSGO_SETTINGS` 指向临时文件；
   `settingsPath()` 在测试下返回空。生产代码不得 import `testing`——
   用 `runningUnderTest()`（`settings_detect_test.go` 置位 `underTest` +
   argv0 `.test` 后缀兜检其他包的测试二进制）。
8. **Windows 子进程必须 `procutil.NoWindow`**：在本机拉 gopls/git/rg 等
   控制台程序时，一律走 `internal/procutil`，避免闪窗。

## 命名与文档规则

- **包名（`internal/*`）**：简短全小写单词（无下划线/驼峰），按职责单向分层（`transport`/`bg`/`procutil` → `workspace`/`buffers`/`settings`/`gitsvc`/`lsp` → `app`）。
- **Go 文件**：全小写蛇形（`snake_case.go`），单文件建议 **≤ 900 行**，按职责后缀清晰区分：
  - `*_view.go`：纯 UI 渲染（如 `explorer_view.go`、`search_view.go`、`tabs_view.go`、`sshpanel_view.go`）
  - `*_actions.go`：用户动作与异步编排（如 `git_actions.go`、`git_diff_actions.go`、`search_actions.go`、`lsp_actions.go`）
  - `*_ui.go` / `*_rows.go`：独立浮层面板与行控件（如 `settings_ui.go`、`settings_rows.go`、`keybindings_ui.go`）
  - `*_windows.go` / `*_unix.go` / `*_other.go`：平台构建标签文件
- **测试文件与用例**：对应源文件的单测放在同目录 `<name>_test.go`；专题回归按功能主题命名（如 `saveconflict_test.go`、`ssh_state_test.go`），**禁止**再新增以临时批次号/阶段号命名的测试文件（`batchXX_test.go`、`s0_*_test.go` 仅作历史保留）。测试函数用 `Test<主题><行为>`，不夹带任务号 `T00xx`。
- **Go 标识符与路径语义**：遵循标准 Go 驼峰（导出 `PascalCase`、包内 `camelCase`，常见缩写全大写：`SSH`/`LSP`/`URI`/`ID`/`URL`/`EOL`/`BOM`/`UTF8`/`UTF16`）。项目内相对正斜杠路径一律命名为 `rel`，宿主机绝对路径命名为 `abs`，避免无语义的 `path` 混用。
- **注释与三层文档边界**：
  - **源码（`*.go`）**：自解释优先，注释率控制在 **≤ 8%**；只留导出符号 1 行 Go doc 与反直觉的 Why / 并发不变量 / 坑点提醒，**禁止**写任务号考古（`T-00xx`/`batchXX`）、"旧代码曾经……"演进史或复述函数名的长段落。
  - **`docs/`（进 git）**：全大写英文名（`docs/ARCHITECTURE.md`、`docs/CONTRACTS.md`），**只暴露契约、公开接口与硬不变量**。
  - **`tmp/`（不进 git）**：过程记忆、决策取舍、调研与实验记录（文档用 `kebab-case-YYYY-MM-DD.md`）。
- **Git 提交、版本与工作区**：
  - 提交信息走 Conventional Commits：`feat|fix|refactor|test|docs|chore|ci(scope): 简短说明`。
  - 发版标签 `vX.Y.Z` 必须与 `mygo.json` `"version"` 严格一致（`main.go` 通过 `//go:embed mygo.json` 读取版本号）。
  - 并行临时工作区统一 `vsgo-b<批次>-w<工号>`（分支 `wurenrumian/vsgo-b<批次>-w<工号>`），合入后立即清理。
  - **推送前 squash**：每次 `git push` 前把本次待推送的提交压成约 **5 个**（3–6 个，按功能/批次分组，不按数量硬切）；需要重写已推送历史时先留备份 tag（如 `pre-squash-YYYYMMDD`），并用 `--force-with-lease`。
  - **单日提交上限**：一天内的提交数尽量不超过 **50 个**；GitHub 热力图按默认分支的 author date/email 统计，超限时在推送前按功能压缩（必要时调整 author date）。

## 常用命令

```powershell
go tool mygo build          # 正式构建（产物见上）
go tool mygo dev            # 开发构建热重载
go test ./internal/<pkg> -run '<Pattern>' -count=1   # 日常改动优先跑受影响包与局部用例
go run ./tools/testshard -n 4 ./internal/app          # app 预编译后多进程分片全量
go test ./... -short -count=1                         # 快速筛查；全量/跨包/发版前由 CI 或分片跑
go vet ./... ; go tool mygo vet . ; go tool staticcheck ./...
gofmt -l .                  # 必须为空
```

> 本地开发与小步改动**优先跑局部测试**（受影响包 + `-run` 过滤相关用例）加 `vet`/`staticcheck`/`gofmt`；
> 除非涉及底层跨包重构或发版前收口，不要动辄在本地拉全量 `./internal/app` 套件。
>
> **派发 worker / 子代理的硬规则**：spec 必须写明只跑受影响包 + `-run` 过滤的定向用例；
> **禁止全量 `go test ./...` 与 `go test ./internal/app -short`**。跨包证据最多列相关包。
> 全量、`-short` 与 `-race` 由协调者在合并后统一跑，或交给 CI；worker 只交定向测试与静态门禁结果。
>
> 测试分层、`tools/testshard` 分片器用法、命名规则与已知 flake 见 `docs/TESTING.md`。

环境变量：`VSGO_PROJECT` / `VSGO_THEME` / `VSGO_SETTINGS` / `VSGO_SHOT`
说明见 README.md 环境变量表。
