# 自动发布

每小时第 17 分钟、推送 main 或手动运行 Actions 时检查各仓库最新公开 Release（含预发布）。以上次正式版的 `versions.json` 为准。插件增删、来源或版本变化、DFL 固定提交变化或安装工具升级时发布并设为 Latest。修改安装脚本后递增 `bundle.json` 的 `installerVersion`。调整顺序、修改说明或重复运行不会发版。

同一版本线自动递增末位。要启用新版本线，将 `bundle.json` 的 `versionLine` 调高，例如 `1.1`，下次组件变化时从 `v1.1.0` 开始。请保留正式版的 `versions.json` 附件。

## 添加 MOD

在 `bundle.json` 的 `mods` 数组中添加一项，移除时删除对应项。只添加可信的公开仓库，插件会在玩家电脑上执行。

- `repo`：GitHub 的 `组织/仓库`。
- `id`：唯一插件目录名，须与 `plugin.json` 的 `id` 一致。
- `archive`：ZIP 附件名，`{tag}` 替换为完整标签，例如 `v1.2.3`。
- `files`：可选，额外文件的「包内路径 → 整合包路径」映射。不能覆盖已有文件。

插件 ZIP 须含 `dfl/plugins/<id>/main.gd` 和 API 2 的 `plugin.json`，版本须匹配标签。根目录的 `INSTALL.md` 会自动收进 `docs/`。Release 需提供 `SHA256SUMS.txt`，校验失败会中止发布。

本地使用 Git、已登录的 GitHub CLI 和 PowerShell 7，运行 `./package.ps1` 生成 `archive/`，不会发布。加 `-SkipPublished` 可模拟自动检查。
