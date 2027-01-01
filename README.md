# Defilade MOD Manager

为 Steam 版 Defilade 管理 DFL 和 DefiladeSE 模组，也可在线安装和更新[汉化补丁](https://github.com/Minidoracat/Defilade_zh/releases/latest)、恢复逆潮整合包备份的模组。安装前可预览文件变更，安装后可检查完整性、更新、卸载或还原原件。

[下载正式版](https://github.com/AsterleedsGuild0/DefiladeModManager/releases) · [开发构建](https://github.com/AsterleedsGuild0/DefiladeModManager/actions/workflows/release.yml) · [使用说明](docs/INSTALL.md) · [构建与发布](docs/RELEASING.md) · [社区模组仓库](https://github.com/AsterleedsGuild0/DefiladeModRegistry)

## 下载与启动

| 平台 | 下载文件 | 启动方式 |
|---|---|---|
| Windows 10/11 x64 | `DefiladeModManager-v版本号-windows-amd64.zip` | 完整解压后运行 `DefiladeModManager.exe` |
| Linux x64 · Steam Proton | `DefiladeModManager-v版本号-linux-amd64.tar.gz` | 安装 GTK 4.14 或更高版本，解压后运行 `./DefiladeModManager` |

请解压到游戏目录之外。旧版 `DefiladeBundle-v1.*` 是历史整合包，不是管理器。玩家不需要安装 Go、WebView2 或 WebKitGTK。若 Releases 尚无管理器版本，可在成功的 Actions 运行中下载 `Windows-版本号-amd64` 或 `Linux-版本号-amd64` 开发包。

## 第一次安装

1. 关闭游戏，启动管理器，确认自动检测到的目录包含 `Defilade.exe`。
2. 在「MOD 管理」勾选 [多人扩容](https://github.com/AsterleedsGuild0/DefiladeMutiPlayer)、[性能优化](https://github.com/AsterleedsGuild0/DefiladeOptimizer)、[战报分析](https://github.com/AsterleedsGuild0/Defilade-AAR) 或 [大厅优化](https://github.com/AsterleedsGuild0/DefiladeLobbyUI)，点击「安装 / 更新所选」。首次安装 DFL 需要联网。
3. 核对来源、版本和文件变更，确认后再写入。要使用 [DefiladeSE](https://www.nexusmods.com/defilade/mods/3)，可直接导入加载器 ZIP 和 [Low Tide](https://www.nexusmods.com/defilade/mods/338) 等插件，在「加载器管理」中独立启停两个加载器。

## 模组从哪里来？

| 渠道 | 如何使用 | 信任边界 |
|---|---|---|
| 内置官方源 | 直接检查更新 | 查询指定的 GitHub Releases，核对安装包摘要 |
| 社区 Registry | 仅已配置的构建可启用 | 校验 TUF 签名、目录版本及安装包摘要；过期或验签失败时不能安装 |
| 自定义数据源 | 添加 GitHub 仓库、HTTPS 地址或本地 `mods.json` | 未经平台审核。新增、改址和重新启用需要确认风险 |
| 本地文件 | 导入 ZIP 或已解压目录 | 由用户判断文件来源，导入不等于通过审核 |

签名只能验证来源和内容，不能保证脚本安全。旧版未确认的自定义源和备份导入的源不会自动连接。停用数据源不会卸载模组。遇到同 ID 冲突时先停用其他来源，切换来源前先卸载旧插件。

## 备份与恢复

安装记录和原件按游戏目录隔离，Windows 位于 `%LOCALAPPDATA%\DefiladeModManager\games`，Linux 位于 `~/.local/share/DefiladeModManager/games`。重装系统前从「设置」导出管理器数据，另行备份游戏存档。若安装被中断，先到「备份与还原」恢复未完成的操作。

## 开发与许可

管理器使用 Go 和 MyGo 原生 UI。正式发行通过 [Manager 工作流](docs/RELEASING.md) 构建。社区签名和分发工具在 [DefiladeModRegistry](https://github.com/AsterleedsGuild0/DefiladeModRegistry) 独立维护，客户端不需要 R2 写入凭据或签名私钥。

管理器采用 [MIT](LICENSE) 许可；[DFL](https://github.com/Tr-st-n/T-Defilade-Mods)、DefiladeSE 和各插件遵循各自许可。
