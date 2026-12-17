# 贡献指南

## 环境

- Go 版本以 `go.mod` 为准（当前 `go 1.27.5`）。本机 Go 较旧时工具链会自动切换，属正常。
- 构建工具是 MyGo：构建在 `go.mod` 中以 tool directive 引入（`go tool mygo build`）。

## 提交前检查（全部必过）

```powershell
gofmt -l .            # 应输出为空；有文件列出就先 gofmt -w <文件>
                      # 注：Windows 上 core.autocrlf=true 的工作区是 CRLF，
                      # gofmt -l 会误报全部文件；CI 用 git archive HEAD 提取
                      # 已提交的 LF blob 后统一 gofmt -l。
go vet ./...
go tool mygo vet .
go tool mygo i18n check -generated
go tool staticcheck ./...
go test ./... -count=1
```

CI 在 Windows / Ubuntu 两平台跑同样的硬门禁（gofmt、两路 vet、i18n check、
staticcheck、全部测试；Linux 额外跑 `-race` 与 darwin/arm64 交叉编译）；
macOS 只保留发版 workflow 的 `.dmg`/`.pkg` 打包 job。staticcheck 已是硬失败，
新增告警必须清零。

## UI 改动与截图回归

涉及视图/布局/主题的改动，先跑截图回归并人工看图：

```powershell
$env:VSGO_SHOT = "E:\Temp\shot.png"
go test ./internal/app/ -run TestScreenshotUI -count=1 -v
```

未设置 `VSGO_SHOT` 时该测试自动跳过。需要拍搜索/选择器状态时可配合
`VSGO_VIEW=search|picker` 与 `VSGO_REPO_DIR=<真实仓库路径>`，在
PR 描述里附上前后截图。

## 设置与测试隔离

- 测试通过 `VSGO_SETTINGS` 指向临时文件；未指向时测试进程也不会读写真实的
  `%AppData%\vsgo\settings.json`（Windows）。不要在新测试里绕过这一点。
- 生产代码不要 import `testing`。判断"是否在测试下运行"请用
  `internal/app` 的 `runningUnderTest()`（`underTest` 标志 +
  测试二进制名后缀兜检），不要引入 `testing.Testing()`。

## 提交风格

- 一次提交只做一件事；标题用简短祈使句，常用前缀：
  `feat:` 新功能、`fix:` 修复、`wip:` 进行中的工程护栏/未完成切片、
  `docs:` 文档、`ci:` CI 调整。
- 提交正文写清关键决策与 deferred 项（没做什么、为什么、后续去向），不要只写"改了 XX"。
- 改动 `CHANGELOG.md` 的 `[Unreleased]` 段（新增功能/修复记一行，护栏类改动记一行即可）。
- 不要提交 `tmp/`（过程记忆，gitignored）与 `build/` 产物。
- 不要执行 `go tool mygo build` 后把产物提交进仓库；标准产物路径是
  `build\windows-amd64\vsgo.exe`（已 gitignore）。

## 发起 PR

按 `.github/pull_request_template.md` 的清单自检：测试通过、gofmt/vet 干净、
UI 改动附截图、CHANGELOG 已更新。
