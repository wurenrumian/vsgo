# VSGO

VSGO 是一个用 Go + [MyGo](https://github.com/egoist/mygo) 构建的原生（非 Electron）
代码编辑器，界面走经典 VS Code 式布局：活动栏（资源管理器 / 搜索 / 源代码管理）、
编辑器标签页、状态栏、命令与快捷键体系。没有内置终端——这是产品决策，不是缺漏。

视觉上它是「经典 VS Code 的骨架 + 更柔和的现代语汇」：钢蓝色强调色（暗色主题
`#4c7da8`、亮色主题 `#3d6fa8` 一带，克制的蓝灰）、圆角浮卡式面板（控件 6px、
标签 8px、浮层 12px 圆角，面板之间只靠背景色阶区分、不画分隔线）、深浅双主题
跟随系统自动切换，文件图标用 Catppuccin 两套风味随主题联动。应用图标为灰蓝
双色圆角方砖 + 白色 Go 吉祥物（默认款 A3）；`assets/icon-candidates/` 里存有
全部候选图标与源图，后续可支持用户自选切换（见项目记忆 T-0031）。

![VSGO 界面（源代码管理视图）](assets/screenshot.png)

## 功能面

- **本地 + SSH 工作区**：打开本地目录，或通过 SSH（agent / 密钥 / 密码认证，
  SFTP + 远程 exec）连接远程主机，在远端浏览、编辑、搜索文件并运行语言服务。
  远程连接档案（主机识别信息，不含密码）会随最近项目一起持久化，可一键重连。
- **LSP 语言智能**：语言服务器进程管理与回退链（如 Go 的 gopls），支持诊断、
  悬停、补全（增量同步）、跳转定义、查找引用、Shift+Alt+F 格式化、F2 重命名、
  Ctrl+Shift+O 大纲、Shift+F12 引用。
- **Git**：在项目所在机器（本地或远程）执行 git，状态分组（已暂存 / 变更）、
  暂存 / 取消暂存 / 丢弃、提交、分支查看与变更 diff。
- **经典 VS Code 式 UI**：Dark Modern / Light Modern 双主题（跟随系统，可在活动栏
  底部一键切换，也可用 `VSGO_THEME` 强制）；Ctrl+P 模糊文件查找、Ctrl+Shift+F
  搜索与替换（Aa/ab/.*、按文件分组、Replace All）、面包屑、文件图标、每项目
  会话恢复（打开的文件、活动标签、树展开状态、侧栏视图与宽度）。

持久化设置默认写在 `<UserConfigDir>/vsgo/settings.json`
（Windows 上为 `%AppData%\vsgo\settings.json`），原子写（临时文件 + rename）。

## 构建与运行

需要 Go（版本见 `go.mod`，目前 `go 1.27.5`；若本机 Go 较旧会自动切换 toolchain）。

```powershell
# 构建生产版（产物按 mygo.json 的 out 配置输出到 build/，如 build\windows-amd64\vsgo.exe）
go tool mygo build

# 开发构建（热重载）
go tool mygo dev
```

也可以构建后直接运行产物，例如 Windows：`build\windows-amd64\vsgo.exe`。

## 测试

```powershell
go test ./... -count=1
go vet ./...
go tool mygo vet .
go tool staticcheck ./...
```

截图回归：设置环境变量 `VSGO_SHOT=<png 路径>` 后运行
`TestScreenshotUI`（`internal/app`）会把当前界面渲染为 PNG；未设置时自动跳过。

## 环境变量

| 变量 | 说明 |
|---|---|
| `VSGO_PROJECT` | 启动时自动打开的项目目录（本地路径），如 `VSGO_PROJECT=D:\Project\foo`。 |
| `VSGO_THEME` | 强制主题：`dark` / `light` / `system`，覆盖设置文件中的 themeMode。 |
| `VSGO_SETTINGS` | 设置文件完整路径。测试用它指向临时文件，保证测试不读写真实用户配置；未指向时测试进程也不会写真实设置。 |
| `VSGO_SHOT` | PNG 输出路径，启用 `TestScreenshotUI` 截图回归；可选配合 `VSGO_VIEW`（如 `picker` / `search`）与 `VSGO_REPO_DIR`（对真实仓库截图）。 |

## 许可

[MIT](LICENSE)
