# Defilade MOD Manager 开发设计

状态：开发与验收基线 · 目标版本 v2.0.0 · 平台 Windows 10/11 x64，Steam 版 Defilade

本设计把 `AsterleedsGuild0/DefiladeBundle` 从整合包发布器改为便携式图形管理器。保留仓库地址、历史标签和 Release。本文描述计划，不代表功能已实现。确认前不改现有发布流程；所有编译、打包和产物验证只在 GitHub Actions 执行。

## 1. 范围和交付物

- 下载 `DefiladeModManager-v2.0.0-windows-amd64.zip`，解压到游戏目录外，运行单个 EXE。无需安装 Go、WebView2 或 .NET，不安装服务，不接管游戏启动。
- 管理器、DFL、MOD 独立更新。管理器仅检测、提示、下载并校验新版，打开下载位置，由用户退出后替换；不静默替换自身。
- 仅管理这套 DFL 及明确受管的插件，不管理其他 DLL 注入器。首版不构建 Linux、Proton、Steam Deck、ARM64 版本。上游 [DFL](https://github.com/Tr-st-n/T-Defilade-Mods) 的 Windows DLL 不是 Linux 原生加载器。
- 不内置 MOD、DFL 二进制、浏览器或大字体库。ZIP 目标 ≤10 MiB，超过时 CI 警告并列出体积变化。首帧目标 ≤1 秒、静置内存目标 ≤60 MiB，均为待测目标，不是发布保证。首帧不等待网络。

## 2. 技术与模块边界

使用 **Go + MyGo Native UI**，固定 `github.com/egoist/mygo v1.0.0-beta.19`，Go 1.27.3 起步（以[该标签 go.mod](https://github.com/egoist/mygo/blob/v1.0.0-beta.19/go.mod) 为准）。使用 [Native 模板](https://github.com/egoist/mygo/blob/v1.0.0-beta.19/docs/getting-started.md)、`ui.View` 和响应式状态，不创建 Web 窗口。Windows 使用 Direct3D 11；不假设缺少图形设备时会自动回退。提交 `go.mod`、`go.sum`，CLI 与库版本一致，升级前跑兼容性检查。

| 路径（拟建） | 职责与约束 |
| --- | --- |
| `main.go`、`mygo.json` | 窗口、单实例、版本资源、服务组装；不包含安装逻辑 |
| `internal/ui` | 中文视图、键盘操作、焦点和进度；仅调用应用服务 |
| `internal/app` | 协调检测、更新、依赖计划、确认及任务取消；向 UI 提供只读快照 |
| `internal/game` | Steam 库解析、Windows 路径身份、游戏进程与 DLL 状态识别 |
| `internal/catalog` | GitHub Releases 查询、外部源、版本选择、冲突处理 |
| `internal/network` | 唯一 HTTP 客户端入口：代理、镜像、超时、缓存、下载校验 |
| `internal/install` | DFL 与 MOD 文件映射、受管清单、事务、恢复、旧整合包迁移 |
| `internal/config` | 设置、凭据引用、日志与版本化配置迁移 |

网络和文件工作在后台执行，通过 MyGo 支持的线程安全调度更新 UI。最多并发下载 3 个文件，进度合并到每秒最多 10 次；同一游戏目录同时只能有一个写事务。任务绑定启动时的目录身份和清单版本，切换目录后丢弃旧检测结果，写入期间禁用切换。

## 3. 界面和用户流程

左侧导航，右侧工作区。默认进入「MOD 管理」。使用系统字体，适配明暗主题、键盘操作和高 DPI；状态用文字标注，不只依靠颜色。窄窗口优先保留名称、状态和操作，详情可展开。

| 页面 | 可执行操作 |
| --- | --- |
| MOD 管理 | 顶部显示游戏目录和 DFL 状态；搜索、筛选、勾选、全选可见项；显示来源、当前版本、目标版本和操作。战报安装后可打开本地页面 |
| 加载器与依赖 | 查看 DFL 修订、API、备份和依赖它的插件；安装、更新、校验、修复、卸载 |
| 数据源 | 查看官方源，添加、编辑、测试、刷新、停用、删除外部源，查看同 ID 冲突 |
| 网络设置 | 选择代理与预设下载线路，分别测试 GitHub API、Raw 和附件 |
| 备份与还原 | 查看备份状态、重试接管、恢复中断操作、预览还原范围 |
| 操作日志 | 按结果筛选本次活动、复制错误、打开日志目录 |
| 设置 | 外观、启动检查更新、版本和下载缓存 |

### 勾选和批量操作

- 行操作只作用于当前项；批量操作只作用于明确勾选项。筛选变化清除隐藏项的勾选，切换游戏目录清空选择。没有可操作项时按钮禁用。
- 「安装/更新所选」安装缺失项、升级有新版本项、跳过已是最新版项，不隐式降级。同版本不同摘要标为异常，不当作普通更新。缺少兼容 DFL 时列出将一并安装的依赖，只确认一次。
- 「卸载所选」仅移除所选受管 MOD，保留 DFL 和用户配置。未安装项跳过。普通卸载后仍记录保留的受管配置，以便重新安装和完全清理。
- 用户先看到每项将执行的动作及冲突。下载和校验全部成功后才写入；批量变更作为一个事务，失败不留下部分升级。离线时仍可查看、卸载、恢复和清理。

## 4. 游戏目录与 DFL 兼容性

1. 优先验证上次手动保存的目录。不再有效时提示，不自动把待执行的操作转向另一份游戏。
2. 读取 `HKCU\Software\Valve\Steam` 的 `SteamPath` 和 `HKLM\SOFTWARE\WOW6432Node\Valve\Steam` 的 `InstallPath`，解析根库和 `steamapps/libraryfolders.vdf`。按 AppID `5246700` 读取 `appmanifest_5246700.acf` 的 `installdir`；清单缺失时检查 `common/Defilade`。规范化并去重。
3. 唯一匹配自动显示，多份由用户选择；始终支持输入、粘贴路径或选择文件夹。检查 `Defilade.exe`、目标 DLL 与目录可访问性。识别目录不等于允许写入。
4. 修改前重新检查游戏未运行、文件未锁定、空间及权限足够、管理器不在游戏目录中。无权限时给出具体路径，不自动提权。未知 DLL、未知备份或矛盾状态只读，禁止猜测覆盖。

沿用 [旧版 Windows 安装器](https://github.com/AsterleedsGuild0/DefiladeBundle/blob/6324fc65cf5b8fdce0e9feddd71b2585df0f80b4/installer/DefiladeBundle.ps1) 的初始基线。后续在本仓库 `main` 分支维护一份 `dfl.json`，记录修订号、上游提交、API、允许的文件及摘要、兼容的原版 DLL：

| 项目 | 初始值 |
| --- | --- |
| 目标 DLL | `libgodotsteam.windows.template_release.x86_64.dll` |
| 兼容原版备份 | `libgodotsteam.beforedfl.dll` |
| 原版 DLL SHA256 | `6535AF56D325AF0FFF52DBB5DE3703D110BB430FDEF4E3026D7ECE617270E530` |
| DFL DLL SHA256 | `55F0291CB5DB3ACDF8F57B837BF2332F3E26AF5407CF5812D0FA62BDABD56EE7` |
| DFL 提交 | `1e32ee15feaec4dc143664135f4a7bb984679136`，API 2 |

- 首装验证原版，先保存不可变原件并复核，再放置兼容备份、核心脚本、游戏版本映射和加载器 DLL。按 [旧版登记规则](https://github.com/AsterleedsGuild0/DefiladeBundle/blob/6324fc65cf5b8fdce0e9feddd71b2585df0f80b4/register-game.ps1) 保留已测试的游戏映射，默认创建空文件 `dfl/ANY_VERSION`，允许 DFL 加载未验证游戏版本的插件。更新和旧版接管保留已有标记，不覆盖原文件。该标记不跳过安装时的 DLL 和备份校验。
- DFL 更新按 `dfl.json` 的递增修订号判断，不对 Git 哈希排序。检查全部已装插件 API 兼容性，保留初始备份和配置。修复只补齐或恢复已确认的受管组件，不覆盖来源未知的 DLL。
- 卸载 DFL 前列出依赖。受管插件允许确认后一并卸载；未接管的 DFL 插件阻止移除加载器并提供处理说明。其他注入器不属于该依赖集合。
- Steam 更新后若当前 DLL 不再是记录的 DFL，禁止直接回写旧原版。若识别为新的已验证原版，提示重新建立独立备份基线；未知版本提示使用 Steam 验证或等待适配，保留原记录。

## 5. 组件、外部源和管理器更新

### 官方组件

默认只有下列三个 MOD。沿用 [旧版 bundle.json](https://github.com/AsterleedsGuild0/DefiladeBundle/blob/6324fc65cf5b8fdce0e9feddd71b2585df0f80b4/bundle.json) 的仓库和附件规则；源仓库均在 `AsterleedsGuild0` 下。

| 名称 / ID | 仓库与 ZIP 模板 | 额外受管文件 |
| --- | --- | --- |
| 多人扩容 `dynamic_teams` | `DefiladeMutiPlayer` · `DefiladeMultiPlayer-{tag}.zip` | `dfl/dynamic_teams.json` 仅缺失时创建，更新保留 |
| 性能优化 `defilade_optimizer` | `DefiladeOptimizer` · `DefiladeOptimizer-{tag}.zip` | 无 |
| 战报 `battle_reports` | `Defilade-AAR` · `BattleReports-{tag}.zip` | `BattleReports.html`；恢复安装前同名页面，不清理用户战报 ZIP |

插件仅提取 `dfl/plugins/<id>/` 内文件，必须含 `main.gd` 和 `plugin.json`，核对 `id`、`api` 和去掉前缀 `v` 的标签版本。上表额外映射是客户端内置白名单，不接受远程任意目标路径。DFL 文件清单独立，禁止 MOD 覆盖核心组件。

### 官方源：直接使用 GitHub

启动时异步检查，也可手动刷新。管理器直接读取各仓库，不需要独立的数据发布服务。

| 组件 | 查询与下载规则 |
| --- | --- |
| 管理器 | 查询 [本仓库 Releases](https://github.com/AsterleedsGuild0/DefiladeBundle/releases) 的最新稳定版，只认匹配版本的 `DefiladeModManager-{tag}-windows-amd64.zip`，忽略旧整合包。尚无管理器正式版时不提示升级 |
| 三个官方 MOD | 内置上表仓库和附件模板。请求 `https://api.github.com/repos/{owner}/{repo}/releases`，排除草稿，按兼容 SemVer 选择最高版本，保留旧包允许预发布的策略并明确标记。直接使用对应附件的 `browser_download_url` |
| DFL | 通过 `https://raw.githubusercontent.com/AsterleedsGuild0/DefiladeBundle/main/dfl.json` 读取审核后的版本信息。按固定提交从 `https://raw.githubusercontent.com/Tr-st-n/T-Defilade-Mods/{commit}/packages/core/files/{path}` 获取白名单文件，不追踪上游最新提交 |

- 管理器和 MOD 优先使用 GitHub API 提供的附件 `digest`，缺失时从同一 Release 的 `SHA256SUMS.txt` 读取对应文件摘要。DFL 逐文件核对 `dfl.json` 中的 SHA256，校验通过后再应用本地游戏映射。
- 版本信息和校验值通过 GitHub 官方 HTTPS 地址获取，可走用户代理。公共镜像只用于已有可信摘要的文件，不能同时提供文件和唯一的校验依据。缺少校验依据时暂停该项下载。
- 单个仓库请求失败或限流时显示该项错误和上次检查时间，不影响其他仓库。可使用已缓存的可信摘要校验同一版本的文件，不能将查询失败显示成「已是最新」。

### 外部数据源

用户主动添加 HTTPS JSON 或本地 JSON；外部源与官方源分开解析，默认只选稳定版，不能声明管理器、DFL、镜像策略或安装脚本。示例为格式说明，不是预装源：

```json
{
  "schemaVersion": 1,
  "name": "社区插件",
  "mods": [{
    "id": "example_mod",
    "name": "示例插件",
    "provider": "github",
    "repo": "Example/ExampleMod",
    "archive": "ExampleMod-{tag}.zip",
    "allowPrerelease": false,
    "dflApi": 2
  }]
}
```

- `github` 只接受合法 `owner/repo` 和单文件名模板。要求从原始 GitHub API 经 TLS 获取附件摘要，或由原始外部源明确绑定版本和摘要；仅从公共镜像得到的摘要不可信。`https` 静态源改用 `version`、`url`、`size`、`sha256`。未签名外部清单只从原始地址经 TLS 或用户指定本地文件读取，镜像只能传输已有独立摘要的附件。外部源发布者能提供可执行游戏脚本，哈希不代表作者可信；添加及地址变更时必须明确提示并确认。
- 来源使用本地不可变 ID；安装键为来源 ID 与插件 ID，磁盘目标以插件 ID 唯一。ID 只允许小写 ASCII 字母、数字、下划线和连字符，拒绝 Windows 保留名。官方 ID 保留；多个外部源同 ID 需明确选定，不自动替换来源。停用或删除源只停止联网，保留本地卸载清单。

## 6. 代理、镜像和缓存

**数据源决定下载什么，镜像决定从哪里获取，代理决定连接怎么走。** 所有请求（含更新检查、测速、重定向和附件）通过同一个网络服务。用户打开浏览器访问项目主页不属于管理器下载。

- 默认直连，可切换 Windows 系统代理或自定义 HTTP、HTTPS、SOCKS5、SOCKS5H。密码由 Windows 凭据管理器保存。代理失败不绕过直连。
- 默认仅 GitHub 官方，测速也不访问第三方。主动启用后可选官方优先、自动选择或指定镜像。无需输入地址；内置 GH-Proxy、GHProxy.net、EdNovas 和 ImCiel，可从项目主分支刷新列表。
- 自动选择按最近测速按资源类型排序。只加速有可信摘要的 GitHub 公开附件或 Raw 文件；版本、摘要和 API 仍走官方。
- 每条候选线路有连接与读取空闲超时；超时、限流、5xx 时有限切换，尊重 `Retry-After`。摘要异常立即丢弃响应并隔离该线路，不能降低校验标准。按 URL 和线路缓存 ETag，304 只能复用已校验内容。
- 流式写 `.part` 并计算摘要，成功后按 SHA256 入缓存。仅在强 ETag、Range 和 `Content-Range` 一致时续传，否则重下；跨线路不拼接部分文件。缓存可清除，备份不可当缓存删除。日志隐藏凭据、查询参数和用户路径中的敏感信息。

## 7. 所有权、备份、恢复和清理

### 持久化边界

| 位置 | 保存内容 |
| --- | --- |
| `%LOCALAPPDATA%\DefiladeModManager\` | 配置、外部源、版本与下载缓存、滚动日志；配置原子替换 |
| `<游戏>\.DefiladeManager\state.json` | 格式版本、游戏身份、状态代次、组件来源和版本、文件与目录所有权 |
| `<游戏>\.DefiladeManager\backups\` | 安装前原件和摘要，更新不得覆盖首次备份 |
| `<游戏>\.DefiladeManager\transactions\` | 同卷暂存、变更前快照、事务日志及提交标记；恢复完成后回收 |

每个受管文件记录相对路径、组件、用途、安装摘要、原始是否存在、原始摘要和备份引用。仅记录管理器创建的目录。状态文件不是删除授权：加载时校验结构、路径白名单、组件边界和备份哈希。损坏时进入只读恢复，不扫描后猜测所有权。

### 写入顺序

1. 先生成预览并确认，下载并校验所有载荷；获取目录写锁后重新核对目录身份、游戏进程、状态代次、原文件摘要及操作前提。计划变化时停止并重新预览，不沿用旧授权。
2. 拒绝 ZIP 绝对路径、盘符、`..`、ADS、尾点/空格、大小写冲突、重复条目、链接和设备名。首版单个插件或 DFL 包限下载 64 MiB、4096 项、单文件 64 MiB、展开总量 256 MiB，读取时计数而非只信 ZIP 头。目标、备份和暂存路径及其父目录拒绝重解析点；不遍历外部链接，不原地截断硬链接文件。
3. 同卷暂存并复核，写入变更前快照及落盘日志。每次替换前核对文件仍与计划一致。安装最后切入 DFL DLL，移除时先验证原版备份再恢复 DLL。每个操作先记意图、后替换并校验。
4. 成功后原子替换状态并提交事务，再回收临时文件。失败或写入中取消时按逆序恢复；崩溃后根据事务 ID、状态代次和文件摘要识别已提交或待回滚，重复恢复须幂等。若发现其他程序修改了文件，停止并保留备份供人工处理。

### 完全清理

选择游戏目录后自动识别 `.DefiladeBundle/versions.txt`，核对历史包与单独升级的官方插件。新版原件和状态验证通过后才移除内容未变化的旧记录，保留未知文件。校验不通过时请在「备份与还原」查看原因并重试。

「仅卸载所有 MOD」保留加载器和配置；「恢复原版游戏」同时卸载加载器，保留配置；「完全清理」还会删除受管配置（包括手动修改）。均先预览再确认。

目标是恢复管理器介入前的目录状态，而非清空游戏目录。`dfl/ANY_VERSION` 也遵循所有权规则：管理器创建的标记随 DFL 移除，安装前已有且未接管的标记保留。

- 只移除确认归属的受管文件。安装前已存在的同名文件恢复原件，未知文件和非空目录保留。
- 未知文件、其他 DLL 注入器及其目录、游戏存档和战报不动。禁止按 `*.dll`、整个 `dfl/` 或游戏根目录递归删除。仅自底向上移除已记录且为空的目录。发现未知 DFL 插件阻止卸载加载器，不影响独立卸载受管插件。
- 卸载或更新发现非配置文件被外部修改时停止相关计划，显示冲突路径；不能用强制清理掩盖冲突。恢复原版和原有文件经校验成功后才删除相应备份。无残留受管记录或待恢复事务时移除空管理目录；如有保留项，明确显示，不能报告已完全还原。

### 从 v1 整合包迁移

识别 `.DefiladeBundle/versions.txt` 及各版本的 `mods.txt`、`existing.txt`、`added.txt`、DLL、插件与战报备份，核对 `report.txt` 和 `report-installed.txt`。按历史顺序找首次安装前的原件，不用最后一次升级备份冒充原版。支持旧版已仅卸载 MOD 的状态。

只读预览后由用户确认接管。验证并复制备份、建立新清单、复核恢复能力，再允许清理已识别的旧记录。历史清单没有完整的逐文件哈希时，用可信历史附件比对，不能仅凭 `plugin.json` 宣称整个目录归管理器所有。无有效历史、手动安装或缺失备份时只显示识别结果和手动恢复指引，不擅自接管。

## 8. GitHub Actions 与切换顺序

### `release.yml`：编译和发布

- `push` 不限制分支和标签；允许手动构建。Windows Runner 使用固定 Go/MyGo 版本、`CGO_ENABLED=0`、`windows/amd64`。执行格式检查、`go vet`、Go 测试、MyGo 无窗口交互测试、发布构建、解压与窗口启动验证。图形环境不可用时明确标记未验证，不把无窗口测试当作真实渲染证明。
- 每次成功构建上传 ZIP 和 `SHA256SUMS.txt`，摘要写入 Actions Summary，列出 EXE/ZIP 字节数和验证结果。普通推送用开发标识及短提交号；正式版本取标签，嵌入版本必须一致。
- 仅 `push` 且 `ref_type == tag` 并完整匹配 `^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$` 时执行发布。分支同名、`v2.0`、`v2.0.0-rc.1`、手动运行都只产出 Artifact。通过独立校验步骤输出布尔值，不把 GitHub glob 当正则。
- 发布任务只下载同次构建产物，复核摘要后创建 Release，不重新编译，不覆盖已有不同摘要的附件。构建默认 `contents: read`，仅发布任务授予 `contents: write`。第三方 Actions 固定完整提交，保护正式发布标签。
- 仅保留管理器构建发布工作流。官方 MOD 发布新版本后由客户端直接发现，DFL 更新由维护者审核后修改 `dfl.json`，均无需发布新版管理器。

### 实施次序

1. 先在 Actions 验证 Windows Native UI、简体中文、目录选择、DPI、单 EXE 启动和体积；不在本机打包。若图形兼容性或体积不达标，记录实测再决定调整。
2. 实现目录检测、状态清单、事务与离线恢复，再实现 DFL、插件及旧版迁移；接入 GitHub 下载和代理后完成界面联调。
3. 验证 `dfl.json`、各仓库附件、清洁安装与回滚，再切换正式发布。原 `.github/workflows/release.yml` 的自动发版必须在首个实现推送时停用，避免旧流程抢发版本。切换完成后移除过时脚本和配置，将本文旧文件引用改为历史提交链接，更新 README、安装与发布说明；历史 Release 不动。

## 9. 验收矩阵

所有写操作使用临时游戏目录及可控测试数据，不接触玩家真实安装。真实上游兼容性与受控测试分开记录。

| 场景 | 必须观察到的结果 |
| --- | --- |
| Windows GUI | 无 WebView 窗口；中文显示及输入、键盘、100%/150%/200% 缩放、长路径和窄窗口可操作；离线启动不等待网络 |
| 目录 | 多 Steam 库、多个安装、无清单、手动中文路径、路径失效、游戏运行、文件锁和目录重解析点均有明确结果 |
| 管理器更新 | 旧整合包、相等/较新版本、预发布、API 限流、超时及摘要不符均不触发错误安装 |
| DFL | 首装创建 `dfl/ANY_VERSION`，重复安装、升级和迁移保留标记；验证修复、依赖阻塞、卸载、Steam 更换 DLL 和备份损坏；恢复原件与首次备份一致 |
| MOD | 三选二批量操作，第三项不变；保留用户配置和原有页面；拒绝错误 ID/API/版本、恶意 ZIP 及外部源越权 |
| 网络 | 系统/直连/自定义代理、错误认证、DNS 路径、镜像超时或返回 HTML、摘要错误、断点续传失败、缓存过期、凭据脱敏 |
| 恢复 | 下载中取消、写入失败、崩溃后重启、提交后未回收、二次恢复、旧版多次升级和仅卸载 MOD 的迁移 |
| 清理 | 在受控游戏目录放入其他 DLL、注入器子目录、战报及未知文件；清理后逐项比对原路径和摘要，全新安装往返不留受管残余 |
| 发布 | 普通分支、同名分支、合法和非法标签、手动运行、发布重试；Release 与构建 Artifact 摘要一致 |

正式发布条件：关键文件保护和回滚用例通过，Windows 图形启动有证据，GitHub 下载与摘要校验通过，正式标签只发布已验证的同一份产物。托管 Runner 无法提供交互桌面时，在具备图形桌面的受控 Windows Actions Runner 验证同一摘要的产物，验证前阻止正式发布。未能验证的真实游戏版本不标为已支持。
