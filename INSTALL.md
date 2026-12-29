# 安装与更新

关闭游戏。在 Steam 库右键 Defilade → 管理 → 浏览本地文件，找到 `Defilade.exe` 所在目录。

## 推荐：脚本安装与卸载

将整个 ZIP 解压到桌面，不要直接解压到游戏目录。

- Windows：双击 `DefiladeBundle.bat`，无需另装 PowerShell 7。
- Linux / Steam Deck（Proton，未实机验证）：在解压目录打开终端，运行 `bash DefiladeBundle.sh`。

脚本自动检查 Steam 登记的游戏库。找到多份安装或找不到游戏时，请粘贴游戏目录路径。

| 选项 | 效果 |
| --- | --- |
| `1` 安装或更新 | 首次安装备份原版 DLL。已有兼容加载器时，替换同名插件，保留个人配置。 |
| `2` 仅卸载 MOD | 按包内 `mods.txt` 移走对应插件，包括手动安装的版本。保留 DFL、配置和其他插件，不恢复旧版 MOD。 |
| `3` 完全卸载 | 校验当前 DLL 和原版备份后恢复原版，将整个 `dfl` 移到备份目录。发现其他插件时，输入 `YES` 才会继续。 |
| `0` 退出 | 不做更改。 |

移出的内容保存在游戏目录的 `DefiladeBundle-backup-*` 中。新版不再创建或读取 `.DefiladeBundle`。旧目录可能含有历史插件备份，确认不再需要后可自行移走。DLL 校验不通过时不要强行覆盖，请按下方说明手动处理。

## 手动首次安装

如果已有 `dfl` 文件夹或原版 DLL 备份，请跳到「更新」，不要覆盖备份。

1. 把游戏目录中的 `libgodotsteam.windows.template_release.x86_64.dll` 重命名为 `libgodotsteam.beforedfl.dll`，保留这份原版备份。
2. 解压整合包，将包中的 DLL 和 `dfl` 文件夹复制到 `Defilade.exe` 旁边。
3. 从 Steam 启动游戏，在主菜单的 DFL 插件列表中确认插件已加载。各插件用法见压缩包中的 `docs/`。离线战报页面 `BattleReports.html` 可以单独放在桌面上。

## 手动更新

已有兼容的 DFL API 2 时，只替换 `dfl/plugins/` 下对应的插件文件夹。保留自己的 `dfl/dynamic_teams.json`，没有时再从包中复制。不要同时启用 `four_v_four`。

整合包默认带有 `dfl/ANY_VERSION`，允许未验证的游戏版本加载插件。游戏更新后若出现异常，删除此文件可恢复版本校验。

## 手动卸载

关闭游戏，移走对应插件文件夹。还有其他插件时请保留 DFL。若不再需要 DFL 且原版备份与当前游戏版本匹配，移走 `dfl` 和整合包 DLL，再把备份改回原名。不确定时用 Steam 验证游戏文件完整性。
