# TESTING

## 测试分层

| 层 | 命令 | 用途 |
|---|---|---|
| 定向 | `go test ./internal/app -run 'EditorWindow\|Picker' -count=1` | 日常改动；worker 只跑这一层 |
| 包级 | `go test ./internal/lsp ./internal/transport -count=1` | 跨文件但仍在一个包内 |
| app 分片 | `go run ./tools/testshard -n 4 ./internal/app -short` | 本地需要 app 全量时用多核 |
| 全量 | `go test ./...` | CI 权威门禁；本地只在生产行为/跨包变更或发版前跑 |

`internal/app` 的 `-short` 套件约 435s（单进程）。`tools/testshard` 把 673 个顶层测试
按名字分成 N 个独立 `go test` 进程；本机 4 片实测约 219s，全部通过。4 是当前测试过的
稳定默认值；更高分片数会放大 Windows 句柄清理和墙钟断言，不建议日常使用。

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
- `-count=1` 会自动追加；显式传 `-count` 时不重复追加。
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

## CI

- Linux：`go test -race . ./internal/...`
- Windows：`go test . ./internal/...`
- 另有 `gofmt`、`go vet`、`go tool mygo vet .`、`staticcheck`。
- 本地测试重组、改名、文档改动不重复拉全量；推送后以 CI 为准。
- 生产代码或跨包行为变更：合并前本地跑一次全量，发版前再跑一次。
