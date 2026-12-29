# Defilade 整合包

[下载预发布版](https://github.com/AsterleedsGuild0/DefiladeBundle/releases) · [安装、更新与卸载](INSTALL.md)

下载 Assets 中的 `DefiladeBundle-*.zip`，不是 Source code。包含 DFL、多人扩容、性能优化和战报插件，以及离线战报页面。用 `Get-FileHash` 对照 `SHA256SUMS.txt`。不含游戏本体。

每小时第 17 分钟、推送 main 或手动运行 Actions 时，按发布时间选取 DefiladeMutiPlayer、DefiladeOptimizer、Defilade-AAR 各自最新的非草稿 Release（含预发布）。校验 GitHub 附件摘要、SHA256SUMS 和插件版本，合并固定提交的 DFL。缺件或校验失败时停止发布。相同版本组合跳过，不覆盖旧附件。

本地需 Git、已登录的 GitHub CLI 和 PowerShell 7。运行 `pwsh -File ./package.ps1` 输出到 `archive/`，不会发布。更换 DFL 或修改整合内容时递增脚本中组合标签的 `v1-` 前缀。
