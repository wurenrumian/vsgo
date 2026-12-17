## 这条 PR 做了什么

<!-- 一句话说清目的；细节/取舍写在正文里。 -->

## 自检清单

- [ ] `go test ./... -count=1` 通过（Windows CI 的 `internal/app` 用 `tools/testshard` 预编译全量分片；UI/行为改动请说明覆盖了哪些测试，必要时补回归测试）
- [ ] `gofmt -l .` 输出为空
- [ ] `go vet ./...`、`go tool mygo vet .` 与 `go tool mygo i18n check -generated` 通过
- [ ] `go tool staticcheck ./...` 无告警（CI 按 Windows / Ubuntu 两平台硬门禁）
- [ ] UI 改动已用 `VSGO_SHOT` 跑截图回归并在 PR 里附前后截图（无 UI 改动勾选 N/A 并说明）
- [ ] 测试没有读写真实 `%AppData%\vsgo\settings.json`（走 `VSGO_SETTINGS` 临时文件）
- [ ] `CHANGELOG.md` 的 `[Unreleased]` 段已更新（如无用户可感知的变化，勾选 N/A 并说明）
- [ ] 没有提交 `tmp/`、`build/` 等过程文件或构建产物

## 备注 / Deferred

<!-- 没做的部分、已知限制、后续去向；没有写"无"。 -->
