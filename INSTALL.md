# 使用说明

以下步骤适用于 Windows 和 Linux。Linux 的差异见「Linux 与 Proton」。

1. 解压到游戏目录外，关闭游戏。首次启动自动查找 Steam 游戏库。多份安装时选择目标；也可浏览或输入 `Defilade.exe` 所在目录后点「应用」。
2. 检查更新后，勾选要安装的 MOD，点击「安装 / 更新所选」。审核目录、文件列表和依赖后确认。DFL 也可在「加载器与依赖」单独安装、检查和修复。保留 `dfl/ANY_VERSION`，游戏更新后插件不一定兼容。
3. 从 Steam 启动游戏。战报插件安装后可在管理器点「打开战报」，用浏览器选择游戏保存的战报 ZIP。管理器不需要常驻。

## Linux 与 Proton

需要 x64 系统和 GTK 4.14 或更高版本（Arch、Fedora 的 `gtk4`，Debian、Ubuntu 的 `libgtk-4-1`）。解压 `DefiladeModManager-v版本号-linux-amd64.tar.gz` 后运行 `DefiladeModManager`。请直接在系统中运行，不要通过 Wine 或 Proton 启动管理器。

- 自动检测原生、Flatpak 和 Snap 版 Steam，以及 `libraryfolders.vdf` 中的其他游戏库。
- 游戏目录下方显示上次启动使用的 Proton 版本和前缀 `steamapps/compatdata/5246700/pfx`。首次使用请先从 Steam 启动一次游戏以创建前缀。「打开用户数据」打开前缀内的 `Godot/app_userdata/Defilade`，其中有 `dfl.log`、日志和用户目录 MOD。
- 自动接管会扫描前缀内的用户目录 MOD。游戏不在 Steam 库中时无法定位前缀，只管理游戏目录内的 MOD。
- 管理器数据位于 `$XDG_DATA_HOME/DefiladeModManager`，默认 `~/.local/share/DefiladeModManager`。删除或重建前缀不影响安装记录。导出的数据只能在同类系统中导入。
- 「系统代理」读取环境变量 `HTTPS_PROXY`、`HTTP_PROXY` 和 `NO_PROXY`。保存代理密码需要 GNOME Keyring、KWallet 等密钥服务。
- Proton 查找文件不区分大小写。提示「目录大小写冲突」时，按提示把已有目录改名，例如 `Mods` 改为 `mods`。

## 本地导入与加载器切换

关闭游戏，在「MOD 管理」选择「导入 ZIP」或「导入目录」，可以多选。同一批次会检查依赖，确认后一起安装。只导入可信作者的文件，管理器不会执行包内的安装程序。

- [DefiladeSE](https://www.nexusmods.com/defilade/mods/3?tab=files)：下载 Windows 版，选择包含 `libsentry.windows.release.x86_64.dll` 和 `mods/DefiladeSE/` 的包。不会安装随包示例。已手动安装的用户无需重装。
- [Low Tide](https://www.nexusmods.com/defilade/mods/338?tab=files)：按作者要求选择 DefiladeSE 1.3.2 或更高版本。可与加载器一起导入，或单独选择包含 `mod.json` 的 `zombie_mode` 目录。更新时重新导入新版包。`saves/` 和运行时生成的文件不会随插件删除。
- DFL 插件需要 API 2 的 `plugin.json` 和 `main.gd`，附带配置或战报页面的插件请选择完整发布包。在线源与本地导入之间切换前先卸载原插件。
- 在「加载器与依赖」切换启用状态只替换对应的 DLL，不删除插件。卸载某一加载器会同时移除依赖它的受管插件。DefiladeSE 可从备份离线修复；更新请重新导入安装包。

## 自动接管 DefiladeSE

关闭游戏，选择游戏目录或点击「检查更新」。管理器先扫描游戏目录，再扫描 `%APPDATA%\Godot\app_userdata\Defilade`（Linux 为 Proton 前缀内的同一目录）下的 `mods`。接管只登记安装记录并备份加载器，不改动游戏文件。已接管的模组可校验、更新和卸载，首次更新后绑定所选来源。缺少依赖或无法安全接管的模组暂时只读，原因见操作日志。

如有同版本原包，可将 ZIP 放在模组目录旁并与目录同名，例如 `mods/zombie_mode.zip`。接管时优先核对包内清单；没有原包时只登记可识别的脚本、资源和清单，未知文件留在原处。存档、个人配置、日志和运行报告不随模组卸载。若更新遇到未接管文件冲突，可先通过「导入 ZIP」导入同版本原包。

管理器会校验 `libsentry_orig.dll`。未找到已知原件时，仍可管理模组，但不能停用、卸载 DefiladeSE 或执行全局还原与清理。可通过 Steam 验证游戏文件后再次检查更新；识别到已知原版 DLL 后可重新启用加载器。未知游戏版本请保留备份。

## 聚合仓库和第三方数据源

「数据源」可复制聚合源模板。同一份 `mods.json` 可以同时发布 DFL 和 SE 模组，使用 `schemaVersion: 1`、`name` 和 `mods` 数组。输入 `用户/仓库` 或 GitHub 仓库地址默认读取 `main/mods.json`；也可粘贴具体文件的 GitHub 页面地址、HTTPS 直链或本地 JSON 完整路径。自定义名称只改变本机显示。

- 每个条目填写 `id`、`name`、`framework`（`DFL` 或 `SE`）。DFL 默认 API 2，兼容原有 `dflApi: 2`。SE 可填 `minSE`，例如 `v1.3.2`。可选 `author`、`description`、HTTPS `homepage`。ID 和版本要与包内清单一致。
- 跟随 GitHub Releases：填写 `repo`（用户/仓库）和 `archive`（如 `Example-{tag}.zip`）。附件需要可信 SHA256。
- 集中托管 ZIP：填写 `url`、`version`（如 `v1.0.0`）、`size`（字节）和 `sha256`。`url` 可以是 HTTPS 直链，或相对清单所在目录的 `packages/example.zip`。可在清单顶层用以 `/` 结尾的 HTTPS `baseURL` 指定下载目录；本地清单使用相对地址时必须填写。
- 同一加载器中不能与内置模组或其他已启用来源重复 ID。不同加载器允许同名 ID。仅添加信任的仓库。

## 网络和更新

「网络设置」可调整单次 HTTP 请求超时（1–600 秒，默认 10 秒），保存后生效。包含下载响应正文的时间，大型模组下载超时可调高。

默认直连 GitHub 官方。连接困难时可在「网络设置」选择系统代理、自定义代理或预设镜像。镜像仅用于可独立校验的下载，版本和校验值仍需访问官方地址。网络失败不影响本地卸载。

启动检查或点击「检查更新」时，管理器会比较已安装的 DFL 修订号和项目 `main/dfl.json` 的修订号。点击游戏目录旁的更新提示可前往「加载器与依赖」，确认后才更新。

在「数据源」输入 HTTPS JSON 地址或本地文件路径。插件可以执行代码，只信任你了解的作者。同 ID 冲突时停用其他源，切换来源前先卸载原插件。选择「安装 / 更新所选」时，如果有新版 DFL，会一并显示在预览中。更新保留已有的 `dfl/dynamic_teams.json`。

「设置」可下载新版管理器，下载校验后在文件管理器定位文件，退出再解压替换。「打开数据目录」会打开 `%LOCALAPPDATA%\DefiladeModManager`（Linux 为 `~/.local/share/DefiladeModManager`），其中存放设置、日志、缓存和管理器更新包。

安装记录、原版备份和中断恢复记录按游戏路径保存在数据目录的 `games` 下。更换 EXE 仍可读取，清理下载缓存不会影响备份。不要手动删除这些数据。可从「设置」打开当前游戏备份目录。

重装系统或迁移电脑前，关闭游戏，选择「导出管理器数据」，将 ZIP 放在安全位置。包含设置、所有安装记录和原件，不含代理密码、日志、缓存、MOD 本体或个人配置。另行保留游戏文件。在新环境选择「导入管理器数据」，仅使用自己导出的 ZIP。原路径不可用时选择对应游戏目录。导入会核对受管文件与备份，不覆盖冲突记录，也不会安装 MOD。

开发版用户请先用原开发版完全清理并确认已还原游戏，再切换到正式版。正式版不会读取、迁移或删除开发版的 `.DefiladeManager`。

## 迁移、卸载和还原

- 选择游戏目录后自动识别旧整合包 `.DefiladeBundle`，联网核对版本。新备份通过校验后自动清理已核实的旧记录，保留未知文件。失败时可在「备份与还原」重试。
- 「卸载所选」保留加载器和配置。卸载加载器前请先移走对应的未受管插件。
- 「恢复原版游戏」保留个人配置；「完全清理」还会删除受管的多人扩容配置，包括你修改过的内容。其他 DLL 注入器、未知文件、存档和战报不删除。
- 操作途中退出，请重新打开同一目录，选择「恢复上次操作」。若原版备份损坏、Steam 已更换 DLL 或文件冲突，请先保留备份和日志，不要手工覆盖新 DLL。必要时通过 Steam 验证游戏文件。
