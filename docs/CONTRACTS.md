# VSGO 契约参考

本文只记录跨包契约：接口、数据模式与硬不变量。架构与包地图见 `ARCHITECTURE.md`；
仓库硬约束见 `AGENTS.md`。符号签名以代码为准。

## 1. `internal/transport`：项目所在机器

- `Transport` 接口（`transport.go`）：上层只见相对路径 + 正斜杠。
  - `CleanRel`/`cleanRel`：`""`/`"."` 归一为 `"."`；绝对路径（`/` 前缀、`X:` 盘符）
    与向上逃逸（`..`、`../…`）一律拒绝。
  - 实现必须拒绝逃出项目根的 rel；删除类入口另有前置拒绝（见下）。
  - `List`/`Stat`/`Read`/`Write`/`Remove` 均接受 `ctx`：前置检查取消；`SSH` 只读操作（`List`/`Stat`/`Read`）在可取消 `ctx` 下支持立即解除阻塞返回 `ctx.Err()`，`Write` 在原子提交前复检取消。
- `Local`：本机目录实现。`RelToAbs` 对非法 rel 回退到根（绝不逃逸）；
  `AbsURI` 保证 `file:///` 前导斜杠（`E:/…` 裸写会解析成主机名）。
- `WSL`（`wsl.go`）：`WSLConfig{Distro, User, Root}`；`Root` 为发行版内 POSIX 路径，
  `""`/`~` 解析为登录用户主目录，`~/x` 相对主目录展开，`cd … && pwd -P` 取得真实路径。
  文件 IO 经 `\\wsl.localhost\<distro>` 共享（写走同目录临时文件 + 原子重命名）；
  执行面固定 `wsl.exe [--user U] --distribution D --cd <abs> --exec <prog>`，
  git 前置 `GIT_TERMINAL_PROMPT=0 GIT_EDITOR=true LC_ALL=C`。
  abs、`AbsURI`/`URIToRel` 一律发行版 POSIX 路径（`file:///home/…`），`URIToRel` 拒绝根外路径与外来 host。
  `ListWSLDistros` 解码 UTF-16LE 输出并过滤 `docker-desktop` / `docker-desktop-data`；非 Windows 返回错误。
- `CaseInsensitiveTransport`：`*SSH` 与 `*WSL` 恒为 false，其余按本机 OS 默认。
- `SSHConfig`：`Host/User/Port/IdentityFile/Password/Root/Logf/HostKeyCallback/
  InsecureIgnoreHostKey/KnownHostsPath/KeepAliveSeconds/KeepAliveInterval`。
  - `Password` 仅内存持有，禁止落盘。
  - `KeepAliveInterval > 0` 时优先于 `KeepAliveSeconds`（允许亚秒间隔，主要供测试）；
    `<= 0` 回退 `KeepAliveSeconds`。两者皆 `<= 0` 不保活；本包不发明默认值（应用层请求 30 秒）。
  - 保活探测失败即关闭底层 client，后续 SFTP/exec 自然失败。
- `ConnState`（`atomic.Int32`，无锁读）：`ConnConnected` → `ConnLost`（保活死亡）
  或 `ConnClosed`（主动 `Close`，终态；Lost 后主动 Close 亦报 Closed）。
- `SetOnDisconnect`：保活死亡时至多触发一次；主动 `Close`（用户断开、park 拆解、bundle 重建）
  **不**触发。死亡后才注册者立即以记录的错误回调。回调在保活 goroutine 上执行，禁止阻塞。
- `PauseKeepAlive`/`ResumeKeepAlive`：仅停探（park），不关连接；park 期间死亡在恢复或下次
  激活探测时发现，不由此路径报告断连。
- `known_hosts`（`knownhost.go`）：默认严格校验、失败关闭。
  - 无记录/文件不存在 → `UnknownHostKeyError`（携呈现密钥，`errors.As` 提取）；
    有记录不匹配 → `HostKeyMismatchError`（`WantFingerprints` vs `GotFingerprint`）。
  - 跳过校验的唯一开关是显式 `InsecureIgnoreHostKey=true`；生产路径必须保持 false。
  - `WriteKnownHost`：0600、幂等追加；`RemoveKnownHost` 匹配明文与 `|1|` 哈希条目、
    其余行（含注释）原样保留、原子重写；`@marker` 行不匹配；文件不存在为无操作。
  - 哈希条目匹配需尝试全部候选拼写（Normalize 形式、裸主机、`[host]:port`），
    因为 OpenSSH 只哈希其中一种。
- SSH 配置（`ssh_config.go`）：`first obtained value wins`；`Port 0` = 未设置（默认 22）。
  缺失文件解析为零值（非错误）；`Match` 块永不贡献别名值。`ListSSHConfigHosts` 只列具体别名
  （纯通配/否定模式不列），结果有上限。
- 删除保护：`Remove` 在任何 SFTP/文件系统调用前拒绝空、根 `"."`、逃逸与绝对 rel
  （`RelToAbs` 会把它们映射到根本身）。
- 命令解析（`resolve`）：PATH 优先，其次非登录 SSH PATH 常缺失的安装位置（如 `~/go/bin`）。
  单飞探测；退出码非零的「确不存在」才可缓存，传输/超时类瞬时失败**永不**缓存空结果。
- 原子重命名（`renameOver`）：`posix-rename@openssh.com` 扩展优先；回退备份交换，
  失败时还原目标，目标不中途删除。

## 2. `internal/settings`：设置存储与合并

- v3/v4 文件拆分与版本：`settings.json` = Prefs 键 + `schemaVersion`；同目录 `state.json` = State 键
  （`Settings` 的 Prefs/State 分组即此划分）。`SchemaVersion = 4`（v3 完成文件拆分，v4 新增
  `Session.Layout + Settings.Windows`）；保存时恒盖当前版本（盖章点在写路径，不信内存值）。
- `Load` 兼容：无 `schemaVersion` = v1；v2 单文件（State 键内嵌于 `settings.json`）完整加载，
  首次保存完成拆分；比本构建更新的版本容忍加载（已知字段归一化，未知字段丢弃），
  内存值归一为当前版本。任一分区缺失/损坏仅该分区回落默认，不拖累另一分区。
- `PartitionMaps`：按调用方键表拆分（本包不硬编码键表归属），prefs 额外盖 `schemaVersion`。
  全表写与合并写共用此规则。
- `MergePartitions(disk, cur, snap)` 三路合并：
  - 普通键：dirty-splice（仅本实例相对快照变更过的键覆盖磁盘；未触碰键保留磁盘值——
    含他写者/手编新增的未知键）；双边同改同键时后保存者（本实例）胜。
  - `recent`/`last`：单边变更取该边整表（含删除，不复活已淘汰项）；双边变更按 `IdentityKey`
    并集、最近 `LastOpened` 胜、上限 8、`last` = 并集首项。
  - `openProjects`：双边变更才并集（本实例顺序优先，其后磁盘独有）；单边走普通 splice。
    `activeProject` 同走普通 splice。
  - `sessions`/`serverOverrides`/`trustedProjects`：按条目键逐项合并，单边触碰的条目保留，删除传播。
  - 任一特殊键解码失败返回错误，调用方回退全表写（不猜测）。
  - 快照不变量：快照恒等于本实例上次 load/save 时的自身分区，**不是**合并产出分区
    （否则陈旧内存值会被标脏并覆盖他写者）。
- `ErrFutureVersion`：磁盘 `schemaVersion` 高于本构建时合并保存拒绝写入（写即降级）；
  其余读/解析失败回退全表写。
- `ReadDiskPartitions`：`settings.json` 在而 `state.json` 缺失（pre-v3）时，以内嵌 State 键
  种子 state 分区，未触碰键不丢。
- `HashState`：本进程最后写入/处理字节的哈希，供监视器抑制自写回声；方法可并发调用（内部互斥）。
- `FolderPrefs`（文件夹级 `.vsgo/settings.json`）：仅白名单键可覆盖（`folderKeysSet`）；窗口级字段
  （缩放/侧栏/最近/会话）永不来自文件夹。`Has*` 区分「未设置」与「显式设为默认」。单字段非法仅丢该字段。
- 原子写：同目录临时文件 + rename；崩溃不留下半写文件。`WritePartitionsData` 同时返回已写出的
  `settings.json` 字节，供应用层 `runtimeHub` 直接更新自写哈希而无需二次回读。
- 应用层 `runtimeHub`：单写者把合并写盘放到后台串行执行（`publishAll` 异步队列；退出/`flushSessionAndSettings`
  走 `publishAllSync`），广播用的合并结果由内存分区解码 `FromPartitionMaps` 得到，不再写后读盘。
- 搜索历史：`searchHistory` 为最近 20 条查询（`MaxSearchHistory`），加载时 `NormalizeSearchHistory` 去空、去重、截断；`PushSearchHistory` 把新查询折到队首。仅用户级。
- 界面字体：`uiFontFamily` 为可选字符串；加载时 `NormalizeUIFontFamily` 去空白，`NormalizeUIFontFamilyAllowed` 丢弃 `ui.FontFamilies()` 之外的家族；空串 = 系统默认。仅用户级。
- 更新偏好：`updatesAutoCheck`/`updatesAutoDownload` 为用户级布尔；`lastRunVersion` 存 State，用于升级后一次性 What's New。自动检查关闭时不得发起后台网络请求。

## 3. `internal/buffers`：打开文档

- `Doc.LanguageID` 的扩展名 → languageID 映射来自纯标准库 `internal/langid`，`buffers` 不依赖 `internal/lsp`。
- `Manager` 以 `RWMutex` 守卫映射与每个 `Doc` 的磁盘元数据；**锁不跨 Transport I/O**：
  后台轮询只读 RLock 下快照。
- `MaxOpenSize`（16 MiB）：超限拒绝以可编辑文本打开（整文件读，无流式通道）。图片/已知二进制
  以只读预览开（字节在 `Doc.ImageData`、缓冲为空）；未知二进制由 NUL 嗅探拒绝（UTF-16 BOM 豁免其 NUL）。
- 编码契约（`DecodeText`/`EncodeText`，`TextMeta` 不透明、只许往返）：内部恒为 UTF-8/LF。解码链：
  BOM（UTF-8 剥离记号、UTF-16 解码记号）→ 严格 UTF-8 → GBK（仅字节级往返成立才认）→
  Windows-1252（必成功）。保存按记录的编码/BOM/EOL 回写（保码回写）；目标字符集不可表示的字符
  降级为 `?`，不静默换字符集。孤立 `\r` 文件记为 LF 并以 LF 写回。`DecodeText` 对不可解码输入
  （截断的 UTF-16）返回 `ok=false`，调用方必须跳过、不得在空文本上替换。
- 外部文档：`Abs != ""` 为唯一标记（无镜像布尔）。只读：永不保存、永不 LSP 跟踪、永不轮询。
  键为 `ExtKeyPrefix + abs`（NUL 不可能出现于项目 rel，故不碰撞）。
- 外部变更：`FetchExternal`（无锁外做唯一一次 Stat，变了才 Read，可在 UI 线程外调用）→
  `ApplyExternal`（UI 线程判定：干净重载、脏冲突、预览字节更新）。`CheckExternal` 为同判定的一站式版，
  供直调者；轮询方用拆分版把 Stat 留在 UI 线程外。
- 保存冲突（`CheckSaveConflict`，UI 线程）：size/mtime 与快照一致 → `SaveOK`
  （同 size 且同 mtime tick 内的改动不可见——已知盲区）；不一致时读回按解码文本与 `savedText`
  基线比（不是与活动缓冲比），内容相同（仅触摸/重写）→ `SaveOK`。无法证明未变（含读失败）
  → `SaveChanged` 拦截，绝不放行。文件消失 → `SaveGone`。外部与图片/二进制文档不设防，恒 `SaveOK`。
- `Save` 失败时文档保持已修改；`SaveAs` 原地换键（顺序保持、旧文件不动），
  目标已被另一打开文档占用时拒绝。

## 4. `internal/workspace`：项目模型

- `Project` = 惰加载缓存：`Children` 首次同步列目录并缓存（目录在前排序）；失败返回 nil 且
  **不缓存**（下次重试，瞬时错误不毒化空目录）；锁不跨 List I/O。`Cached` 反映真实缓存状态（失败后恒 false）。
- `Invalidate` 全清，`InvalidateDir` 只清一目录。
- `WalkAllCtx(ctx, maxDepth, maxFiles)`：有界遍历。`ctx` 取消即止（返回已收集）；深度上限与文件数上限
  仅当参数 `> 0` 生效（根 `"."` 为深度 0）。`WalkAll` = `WalkAllCtx(bg, 16, 20000)`，
  尽力而为，列举错误跳过子树。

## 5. `internal/gitsvc`：Git 服务

- `Service` 对「项目所在机器」执行 git；本包无 UI 依赖。触碰索引/工作区的命令（状态/暂存/commit/checkout）
  由 `cmd` 互斥串行（防 `.git/index.lock` 竞争）；网络命令（fetch/pull/push 及其远端分支操作）由 `net`
  互斥串行，与本地命令互不阻塞；只读类（log/branch/show/blame/ls-files）不取锁。
- 参数三档：
  - `safeGitArgs`（写/网络）：保守保留 `-c core.fsmonitor=false`、`diff.external=`、`core.pager=cat`。
    **不**碰 `core.hooksPath` 与凭据配置：写命令由应用层 Trust Mode 门控，受信仓库的合法 hooks 必须运行。
  - `safeReadArgs`（只读）：在上基础上加 `core.hooksPath=/dev/null`——只读命令可对不受信仓库运行，
    `.git/config` 的钩子脚本不得执行。
  - `safeNetworkArgs`（fetch/pull/push）：等同 `safeGitArgs`；`credential.helper`/`core.askPass` 故意保留
    （HTTPS 远程依赖用户凭据助手）。
- `Status.NotRepo`（真·非仓库）与 `Status.Err`（瞬时失败）互斥语义：`Err` 置位时 `NotRepo` 必为 false，
  调用方必须保留上一份状态、不得发布空快照（防「非仓库」闪烁与徽章清空）。
- `FileStatus.Dirty()`：porcelain v2 XY 码 `'.'`（及 v1 `' '`、零值 0）为干净；`?` 未跟踪、`U` 冲突、
  任一侧非干净码即脏。`Refresh` 用 `--untracked-files=all`（未跟踪目录逐文件列出，供 SCM 逐文件暂存）；
  `Ignored` 单独收集（去尾斜杠、有上限），不进 `Files`。
- `projectPrefix`：项目根在仓库内的相对前缀（根相同时 `""`）。仅在结果「落定」（rev-parse 成功或确为非仓库）
  后缓存；瞬时失败保持未落定，下次调用重试，不把 `""` 锁死。本地路径做符号链接/8.3 规范化后比较；
  大小写折叠仅本地 Windows。
- 分支：`CreateBranch(ctx, name, start, checkout)` 先 `check-ref-format refs/heads/<name>`，再
  `checkout -b` 或 `branch`；`DeleteBranch` 拒绝当前分支，`-d`/`-D` 由 `force` 决定；
  `BranchMerged` 先验证两个 ref 再 `merge-base --is-ancestor`（传输层丢退出码时，非 fatal 失败按未合并处理）；
  `DeleteRemoteBranch` 用 `push <remote> --delete <branch>`，`SplitRemoteBranch` 以首个 `/` 拆分远程跟踪名。
  这些写操作都持 `cmd` 锁；网络删除走 `safeNetworkArgs`。

## 6. `internal/lsp`：语言服务器

- `Manager` 生命周期：`serverFor` 同步单飞拉起（并发调用者复用首台服务器）；信任门关闭
  （`SetDisabled(true)`）时任何路径不启服，跟踪文档保留，重新启用后由同步循环补开。`StopServers`
  全停但管理器仍可用（文档忘却服务状态，重启后重新 didOpen）；`Close` 后不再启服。每台服务器的进程/会话
  绑其自身可取消 ctx：取消即强杀（关停链：shutdown 请求 → exit → 关 stdin → 等待 → cancel）。
- 崩溃退避与熔断（按服务器键）：指数退避；**2 分钟内 ≥5 次**启动/初始化失败触发熔断。
  手动重启路径（`StopServers`/重新启用）清零。
- 负 `LookPath` 缓存：transport 查无结果缓存 60 秒（按解析后的命令串为键，命令覆盖变更自然未命中）；
  正结果永不缓存。
- `textDocumentSync` 协商（`parseSyncKind`，默认 Full）：`0 None`（不发同步通知，仅推进标记）、
  `1 Full`（整文档）、`2 Incremental`（行粒度范围替换，见 `lineDiff`；范围终点列按协商编码）。
  同步循环以 ~120ms 防抖（版本稳定后才发），`RequestSync`+`WaitSynced` 供代码动作/保存链跳过防抖。
- 位置编码：协商优先 `utf-8`（与编辑器字节列恒等），否则 `utf-16` 并换算
  （`ByteColToUTF16`/`UTF16ColToByteCol`，行内、多字节字符中间列吸附到字符起点）。
  `Location`/`Edit`/`Range`/`Symbol` 的列均在目标服务器编码单位下，由调用方按行文本换算。
- JSON-RPC：`Content-Length` 帧，单帧上限 64 MiB（`maxRPCMessageBytes`，防损坏长度驱动无界分配）；
  无 id/null id 为通知；字符串 id 原样回显；非数字字符串 id 永不命中客户端调用。
- 能力门：`typeDefinition`/`implementation` 未在 initialize 结果中声明 → `ErrUnsupportedNavigation`；
  `sourceDefinition` 无标准声明字段，恒不设门直发。代码动作仅收携带 WorkspaceEdit 的条目且仅本档编辑；
  命令型条目拒绝执行（不出本包范围）；`TextDocumentEdit.version` 与最后发送版本不符 → 整条拒绝。
- 规格注册表（`specs.go`）为纯数据表：每语言一条偏好链，按序探测、首个在宿主机存在者胜。
- 状态回调：`OnServerStarting(specName)` 在命令探测通过、即将 `Launch` 并等待 `initialize` 前触发；
  `OnServerState(specName, running, err)` 在初始化就绪、启动失败或进程退出时触发。

## 7. `internal/bg` 与 `internal/procutil`

- `bg.Go(fn)`/`AfterFunc`：后台唯一入口。任务计入 `Running()`（长生命周期循环不要用，走普通 goroutine，
  否则计数永不归零）。任务内 panic 先通知 `SetPanicHandler` 注册的钩子（在 panic 的 goroutine 上、
  重新抛出之前），再以**原样值**重新抛出——崩溃语义不变、日志先落盘；无钩子时等价裸 `go func`。
  钩子自身 panic 被吞掉，绝不替换原始 panic。`SetPanicHandler(nil)` 清除钩子。
- `procutil.NoWindow(cmd)`：本地子进程必经。Windows 以 `CREATE_NO_WINDOW` + `HideWindow` 启动
  （gopls/git/rg 不闪控制台），其他平台无操作。返回 `cmd` 本身供链式调用。

## 8. `internal/app` 对外边界（只读契约）

- 入口：`New()`（建 App，内部完成环境/设置主题解析）、`OpenProjectSoon(t)`（首帧打开，意图按 transport
  类型定信任级，见下）、`NotifyCrashLogSoon(path)`（首帧至多提示一次残留崩溃日志）、
  `SetThemeMode(mode)`（仅 `system|dark|light` 有效，调用前生效）、`CrashLogDir()`（设置文件旁
  `crashlogs/`；设置禁用时为 `""`，崩溃落盘静默无操作）、`View()`（构建/事件在 UI 线程）。另有窗口编排面：
  `AttachWindow`、`ActiveOrSelf`、`FocusActiveWindow`、`OpenLaunchPaths`（单实例转发与启动打开共用）。
- Trust Mode 三道门（`resolveTrust`）：有过信任标记恒受信；显式本机打开默认受信；启动恢复与一切远程打开
  默认受限。受限仅关闭三门——不启 LSP、不应用文件夹设置、禁 Git 写命令——编辑/保存/搜索/文件树照常。
  标记只存本机 `state.json`（`TrustedProjects`），不向远程同步。
- 线程契约：UI 线程唯一构建视图/写信号；IO 在 `bg.Go` 线程执行，结果经 `App.postRun` 投递回 UI 线程后
  才改状态；后台回写前自检 bundle 仍为当前且未销毁，迟到结果按代数丢弃。
- 生命周期 ctx：App 根 ctx（`rootContext`，`newApp` 建）→ bundle ctx（派生自根，`closeBundle`/`destroyBundle` 只取消单个 bundle，parked 保活）→ 请求 ctx；应用终局（`destroyAllBundles`，含窗口关闭 `disposeForClose`）只取消根一次（`cancelRoot` 幂等），parked bundle 的 watcher/LSP/轮询随之退出。`gitCtx`/`deleteLifecycleCtx`/SSH 拨号无 bundle 时回退根 ctx 而非 `Background`；`transport` 同步 API（如 `NewSSH`/`resolve`）与测试 helper（`pollExternalOnce`）保留 `Background` 包装。
- 环境变量（用户面）：`VSGO_PROJECT`（启动打开目录）、`VSGO_THEME`（`system|dark|light`）、
  `VSGO_SETTINGS`（设置文件路径，测试隔离用）、`VSGO_SHOT`（截图运行：跳过单实例锁）、
  `VSGO_NEW_INSTANCE=1`（第二进程逃生口）、`VSGO_KEYBINDINGS`（键位文件路径，优先于默认位置）。
  开发截图另认 `VSGO_GALLERY`（目录，批量状态图）、`VSGO_REPO_DIR`（真实仓库）、
  `VSGO_VIEW`（`editor|search|picker|settings|keybindings`）、`VSGO_MINIMAP=1`。
  启动旗标 `-project`/`-theme` 优先于同名环境变量；位置参数后旗标不再解析（flag 包语义）。
  `VSGO_DELETE_PATH`/`VSGO_DELETE_ISDIR` 是删除到回收站时传给子进程的内部变量，非用户契约。
- 启动分类（`internal/launch`）：显式 `-project`/`VSGO_PROJECT` 原样取用（存在性交由 transport）；否则首个现存目录
  为项目、其余目录忽略；现存文件（支持 `:line[:col]` 1-based 落点）加入打开列表；纯文件启动（无显式项目
  且无目录参数）置 `FileOnly` 且 `ProjectDir` 保持空，以轻量纯编辑窗口打开，不把父目录认作项目；
  不存在路径忽略且不创建（单实例转发按发送方 cwd 锚定）。
