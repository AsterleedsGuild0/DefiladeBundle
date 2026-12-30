# Defilade MOD Manager

Windows 10/11 x64 · Linux x64（Steam Proton）· Steam Defilade · Go + MyGo Native UI

[正式版](https://github.com/AsterleedsGuild0/DefiladeBundle/releases) · [开发构建](https://github.com/AsterleedsGuild0/DefiladeBundle/actions) · [使用说明](INSTALL.md) · [发布](RELEASING.md)

Windows 下载 `DefiladeModManager-v版本号-windows-amd64.zip`，完整解压到游戏目录外，运行 `DefiladeModManager.exe`。Linux 下载 `DefiladeModManager-v版本号-linux-amd64.tar.gz`，解压后运行 `DefiladeModManager`，需要 GTK 4.14 或更高版本。旧的 `DefiladeBundle-v1.*` 是历史整合包，不是管理器。首次安装 DFL 需要联网，不需要安装 Go、WebView2 或 WebKitGTK。

关闭游戏，确认检测到的目录，勾选需要的 MOD 并点击「安装 / 更新所选」。管理器会同时准备 DFL，确认变更后才写入。默认提供[多人扩容](https://github.com/AsterleedsGuild0/DefiladeMutiPlayer)、[性能优化](https://github.com/AsterleedsGuild0/DefiladeOptimizer)和[战报分析](https://github.com/AsterleedsGuild0/Defilade-AAR)。

[DefiladeSE](https://www.nexusmods.com/defilade/mods/3) 和 [Low Tide](https://www.nexusmods.com/defilade/mods/338) 等插件可在「MOD 管理」多选本地 ZIP 一并导入，也可导入已解压目录。在「加载器与依赖」可独立启停 DFL、DefiladeSE，或同时启用。

安装记录和原件保存在 `%LOCALAPPDATA%\DefiladeModManager\games`（Linux 为 `~/.local/share/DefiladeModManager/games`），按游戏目录隔离。重装系统前请从「设置」导出管理器数据。管理器采用 [MIT](LICENSE) 许可，[DFL](https://github.com/Tr-st-n/T-Defilade-Mods) 及各插件遵循各自许可。
