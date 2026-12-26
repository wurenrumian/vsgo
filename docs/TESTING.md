# TESTING

## 测试分层

| 层 | 命令 | 用途 |
|---|---|---|
| 定向 | `go test ./internal/app -run 'EditorWindow\|Picker' -count=1` | 日常改动；worker 只跑这一层 |
| 包级 | `go test ./internal/lsp ./internal/transport -count=1` | 跨文件但仍在一个包内 |
| app 分片 | `go run ./tools/testshard -n 4 ./internal/app -short` | 本地需要 app 全量时用多核 |
| 全量 | `go test ./...` | CI 权威门禁；本地只在生产行为/跨包变更或发版前跑 |

`internal/app` 现含 1,150+ 个顶层测试。`tools/testshard` 先用 `go test -c` 预编译一次测试
二进制，再把顶层测试按名字分成 N 个独立进程并发执行（每个进程以包目录为工作目录，环境与
`go test` 一致）；单个分片的 `-run` 模式若超过 12KB 会自动拆成多段顺序执行，避开 Windows
32KB 命令行上限。4 是当前测试过的稳定默认值，更高分片数会放大 Windows 句柄清理和墙钟断言，
不建议日常使用。CI 的 Windows 腿已跑完整 app 套件（不再带 `-short`）。

## 为什么不用 t.Parallel

大量 app 测试通过 `t.Setenv("VSGO_SETTINGS", ...)` 或 `t.Setenv("VSGO_KEYBINDINGS", ...)`
隔离配置。`t.Setenv` 是进程级状态，Go 明确禁止它和 `t.Parallel()` 同时使用。

需要多核时用**进程分片**，不要给这类测试加 `t.Parallel()`：

```powershell
go run ./tools/testshard -n 4 ./internal/app -short
go run ./tools/testshard -n 4 -procs 2 ./internal/app -count=1
go run ./tools/testshard -n 2 -list '^TestEditorWindow' ./internal/app
```

- `-n`：分片数，默认 4。
- `-procs`：每个分片的 `GOMAXPROCS`，默认 2；0 表示继承。
- `-list`：用于列出并筛选顶层测试名的正则，默认 `^Test`。
- 其余测试参数（如 `-short`、`-v`、`-count=1`）会翻译为测试二进制的 `-test.*` 参数后透传；
  `-count=1` 会自动追加，显式传 `-count` 时不重复追加。
- 不支持自己传 `-run`（分片器需要独占该参数）。
- 任一 shard 失败时整体退出码为 1，并打印该分片的完整输出。

分片进程之间不共享 `VSGO_SETTINGS`、临时目录、端口和 Go 测试进程缓存，因此适合
现有测试模型。不要把分片数量开得远大于 CPU 核数；UI/文件系统测试在过度并发下会
出现时序抖动。

## 测试文件命名

- 按主题命名：`editor_window_test.go`、`picker_test.go`、`save_chain_test.go`。
- 不要新增 `batchXX_test.go`、`s0_*_test.go`、`s1_*_test.go` 等批次/阶段命名。
- 测试函数用 `Test<主题><行为>`，不夹带任务号（`TestBatch19...`、`TestS2...`）。
- 单文件建议 ≤900 行；混合主题按用例拆到对应主题文件。
- 纯文件搬运/改名不改断言、不删用例；用例数前后必须一致。

## 隔离规则

- 测试必须把 `VSGO_SETTINGS` 指向 `t.TempDir()` 下的临时文件；绝不能读写真实用户设置。
- 需要键盘配置时同样用 `VSGO_KEYBINDINGS` 临时文件。
- 临时项目目录用 `t.TempDir()`；不要写仓库内的固定路径。
- 网络测试用 `127.0.0.1:0` 让内核分配端口，不用固定端口。
- Windows 子进程仍走 `internal/procutil`，测试里不要绕过。

## 已知 flake

遇到失败先单独重跑该用例，确认是否时序抖动，再决定修测试还是修产品：

```powershell
go test ./internal/app -run '^TestPickerSingleClickFirstRowFloats$' -count=1
```

- `TestPickerSingleClickFirstRowFloats`：高并发负载下 picker 可能仍在 Loading；单独重跑通常通过。
- `TestSoftWrapTogglePersists`：Windows 时序，历史上修过一次。
- `git_base_cache` 相关：`index.lock` 竞争；等待重试。
- `TestCommitRowReclick`：状态刷新竞争，已有条件 skip 兜底。

## Frame budgets

位置：`internal/app/frame_budget_test.go`，函数以 `TestFrameBudget` 开头。
定向运行：`go test ./internal/app -run 'TestFrameBudget' -count=1`。

预算只用 `ui.Tester.Stats()` 的确定性计数（`Made`/`Bindings`/`Painted`/
`Reused`/`Moved` 等增量），不用墙钟时间：CI 抖动下墙钟断言必 flake，
计数则与字体/DPI/机器无关。每个用例在常量注释里写基线 commit 与实测
增量，`Made` 是主要门禁（节点重建 = 保留式 UI 被破坏）；同时断言
`Bindings > 0` 之类的正向证据，防止动作根本没发生。失败时输出
before/after 全量计数。

覆盖：空闲 5 帧（Made 0）、编辑器输入一字（Made ≤ 50 且 Bindings > 0）、
Explorer 悬停/图标按压（Made 0；文件行按压预览挂载 Made ≤ 50）、
Picker 200 条纯数据 fixture 连打 5 键（每键 ≤ 50、总量 < 开 picker 的
2 倍）、resize 往返（Made 0）、`diagCount` 状态栏更新（Made 0）、
交互后 `tt.Untracked()` 为空。

更新预算的规则：

- 先复现并读数：`go test ./internal/app -run 'TestFrameBudget<Name>' -count=1 -v`，
  日志里有该动作的 delta。用例顶部注释同步改成新基线 commit + 实测值。
- 预算只能随真实优化下调，或随有意的行为变化上调（例如新增必须挂载的
  节点），上调时在提交信息里说明原因与新实测值。
- 不得为了过测试把预算放宽到失去意义（例如把 Made 0 放宽到整树量级）；
  超预算先按“每帧重建”定位是哪棵子树在重建，修产品或修用例的动作范围，
  再谈预算。
- `benchmark`（`bench_test.go`）测墙钟吞吐，与门禁互补：数量变了先看
  benchmark 的输入规模常量，不要混改两处口径。

## 截图回归

`TestScreenshotUI` 在 headless `ui.Tester` 上渲染真实 View，不需要窗口：

```sh
VSGO_REPO_DIR=$PWD VSGO_VIEW=editor VSGO_MINIMAP=1 \
  VSGO_SHOT=assets/readme/editor.png go test ./internal/app -run TestScreenshotUI -count=1
VSGO_GALLERY=gallery go test ./internal/app -run TestScreenshotUI -count=1
```

- `VSGO_REPO_DIR` + `VSGO_SHOT`：单图；`VSGO_VIEW` 取 `editor`、`search`、`picker`、
  `settings`、`keybindings`，默认是真实仓库的 Source Control 视图。附加开发调试变量：`VSGO_SHOT_W`/`VSGO_SHOT_H`（画布尺寸）、`VSGO_SHOT_FILE`/`VSGO_SHOT_LINE`/`VSGO_SHOT_CAT`/`VSGO_SHOT_QUERY` 与 `VSGO_VERIFY_SHOTS`（像素对比度截图输出目录）。
- `VSGO_GALLERY`：一次输出 welcome/explorer/search-empty/source-control/problems/errors/
  ssh-panel/settings/commands/keybindings 十张状态图。
- 截图只读真实仓库代码，不写设置；README 的 `assets/readme/*.png` 由上述命令生成。
  生成含 SSH 主机列表等本机配置的截图时不得提交（隐私）。

## CI

- 触发：`push` 仅 `master` 分支 + `pull_request`（tag 发版由 `release.yml` 负责，避免双跑）。
- Linux：`go test -race . ./internal/... ./tools/...` + `go mod tidy -diff`；Windows：非 app 包 `go test -count=1`，app 用
  `tools/testshard -n 4 ./internal/app` 跑无 `-short` 全量。
- 另有 `gofmt`（`git archive HEAD` 提取已提交 LF blob 后一次 `gofmt -l`）、`go vet`、
  `go tool mygo vet .`、`go tool mygo i18n check -generated`、`staticcheck`。
- 本地测试重组、改名、文档改动不重复拉全量；推送后以 CI 为准。
- 生产代码或跨包行为变更：合并前本地跑一次全量，发版前再跑一次。

## 发布流程

`release.yml` 由 `v*` tag 或 `workflow_dispatch`（必填已存在的 `tag` 输入）触发：
`verify` 创建 draft Release；`build-all`（Linux/macOS 交叉编译）与 `setup-windows`（先跑 Windows 全量测试再构建安装包）上传核心
产物；`package-macos` 在 `macos-latest` 上补 `.dmg`/`.pkg`；`publish` 等待三者后下载产物并调 `tools/releasecheck -verify-hashes` 校验精确资产、
真实 SHA-256 校验和与更新清单再把 draft 转正，仅显式 `workflow_dispatch` `allow_partial=true` 才允许省略
macOS `.dmg`/`.pkg` 并在 Release 说明标注。无私钥时跳过 `update-*.json` 上传；`SHA256SUMS-windows.txt`
固定 LF 换行。
