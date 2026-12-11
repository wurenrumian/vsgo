# AGENTS.md — 仓库地图与硬约束

给在本仓库工作的 agent / 贡献者：先读这里，再读代码。

## 仓库地图

| 路径 | 职责 |
|---|---|
| `main.go` | 入口：建窗口（隐藏标题栏、经典 VS Code 标题栏自绘）、`VSGO_PROJECT` 启动打开项目、崩溃日志与 panic handler 接线。 |
| `internal/app` | 编辑器外壳：窗口信号、按域拆分的视图/编辑/Git/SSH/设置 UI、命令接线、主题与图标（详见 `docs/ARCHITECTURE.md`）。 |
| `internal/settings` | 独立设置存储/合并层：数据模型、规范化、原子分区读写（`settings.json`/`state.json`）、3-way 合并与自写哈希抑制。 |
| `internal/lsp` | LSP 管理：服务器进程拉起/熔断与回退链、JSON-RPC、文档同步（Full/Incremental）、UTF-16↔UTF-8 位置换算、诊断/悬停/补全/定义/引用/格式化/重命名/大纲。 |
| `internal/gitsvc` | Git：对"项目所在机器"（本地或远程）执行 git，porcelain v2 状态解析、分支、stage/unstage/discard、commit、stash、blame/history、hunk 与 diff base。 |
| `internal/transport` | 传输抽象："项目文件所在机器"。本地实现走 os/exec，SSH 实现走 SFTP + Exec（agent/密钥/密码/keyboard-interactive、known_hosts、保活与原子 `ConnState`）。其上层只见相对路径 + 正斜杠。 |
| `internal/workspace` | 项目模型：Transport + 惰加载目录列表与限深限量 `WalkAllCtx`，喂文件树与快速打开。 |
| `internal/buffers` | 打开的文档：RWMutex 保护的相对路径→`Doc` 映射、编码/BOM/CRLF 读写、外部变更检测。 |
| `internal/bg` | 后台任务基础设施：`bg.Go` 统一 panic 恢复与崩溃日志回调。 |
| `internal/procutil` | 子进程启动（主要是 Windows）：CREATE_NO_WINDOW + HideWindow，防 gopls/git/rg 闪控制台窗。 |

构建配置：`mygo.json`（name/identifier/version/out）。identifier 为
`io.github.wurenrumian.vsgo`；version 与 `main.go` 的 `appVersion` 常量双写同步。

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

## 常用命令

```powershell
go tool mygo build          # 正式构建（产物见上）
go tool mygo dev            # 开发构建热重载
go test ./... -count=1
go test ./... -short -count=1   # 快速模式：跳过最慢的夹具重测试（CI 仍跑全量）
go vet ./... ; go tool mygo vet . ; go tool staticcheck ./...
gofmt -l .                  # 必须为空
```

环境变量：`VSGO_PROJECT` / `VSGO_THEME` / `VSGO_SETTINGS` / `VSGO_SHOT`
说明见 README.md 环境变量表。
