# Defilade 整合包

**[下载最新版](https://github.com/AsterleedsGuild0/DefiladeBundle/releases/latest)** · [安装、更新与卸载](INSTALL.md)

适用于 Windows Steam 版 Defilade v0.1.281。已含 DFL 加载器，不需要另外安装。请下载 `DefiladeBundle-v版本号.zip`，不要选 `Source code`。

| 功能 | 怎么用 |
| --- | --- |
| [多人扩容](https://github.com/AsterleedsGuild0/DefiladeMutiPlayer) | 在私人房间点队伍人数旁的箭头，默认每队最多 8 人。好友请安装相同版本。 |
| [性能优化](https://github.com/AsterleedsGuild0/DefiladeOptimizer) | 在房间设置中调整本机画质。房主载具并行为实验功能，默认关闭。 |
| [战报](https://github.com/AsterleedsGuild0/Defilade-AAR) | 用浏览器打开 `BattleReports.html`，选择游戏保存的战报 ZIP。 |

## 安装或卸载

关闭游戏，把 ZIP **完整解压到游戏目录以外**，例如桌面。不要在压缩包内运行。

- **Windows**：双击 `DefiladeBundle.bat`。
- **Linux / Steam Deck**：使用 Proton 运行 Windows 版游戏，在解压目录打开终端，运行 `bash DefiladeBundle.sh`。尚未在真实 Proton 环境验证。

脚本会自动查找游戏。确认显示的目录正确后，输入数字并按回车：

- `1` 安装或更新。先备份，再替换整合包中的同名插件。其他 MOD 不动。
- `2` 卸载整合包的 MOD，保留 DFL、配置和备份。适合还要玩其他 MOD 的玩家。
- `3` 完全卸载并恢复原版游戏。校验原版 DLL，恢复成功后清理备份。
- `4` 打开战报分析工具。也可以直接双击游戏目录里的 `BattleReports.html`，不需要保留解压目录。
- `0` 退出。

请保留游戏目录里的 `.DefiladeBundle`，卸载要用它。没有备份的旧版请参考[手动卸载](INSTALL.md#手动卸载)。

[维护者：添加 MOD 与自动发布](RELEASING.md)

## 许可

整合包的安装脚本和打包工具采用 [MIT 许可](LICENSE)。DFL 和各 MOD 保留各自的版权与许可，随包提供的许可文件见 `docs/`。
