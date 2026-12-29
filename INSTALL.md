# Defilade 整合包安装说明

适配 Windows Steam v0.1.281。关闭游戏，在 Steam 库右键 Defilade → 管理 → 浏览本地文件，找到 `Defilade.exe`。

1. 首次安装且没有 `dfl` 或备份时，将原版 `libgodotsteam.windows.template_release.x86_64.dll` 改名为 `libgodotsteam.beforedfl.dll`。切勿覆盖备份。
2. 把整合包中的 DLL 和 `dfl` 放在 `Defilade.exe` 旁。已有兼容 DFL 时不要换 DLL，只替换三个同名插件目录，缺少 `dfl/dynamic_teams.json` 时才复制默认配置。不要同时启用 `four_v_four`。
3. 启动游戏确认插件列表中有 Dynamic Teams、Defilade Optimizer、Battle Reports。联机请统一版本。离线战报用浏览器打开 `BattleReports.html`。详见 `docs/` 和 `VERSIONS.md`。

整合包自带的 `dfl/ANY_VERSION` 允许未验证的游戏版本加载插件，不保证兼容。删除该文件可恢复加载器版本校验。房主载具并行默认关闭，尚未验证跨机器同步。

卸载时关闭游戏，移走三个插件目录。若无其他插件依赖 DFL 且原版备份与当前游戏版本匹配，可移走 `dfl` 和整合包 DLL，将备份改回原名。无法确认时使用 Steam 验证游戏文件完整性。
