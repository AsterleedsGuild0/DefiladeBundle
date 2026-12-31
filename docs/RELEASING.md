# 构建与发布

根目录 `VERSION` 只写基础版本号，不带 `v`。本地运行 `go run ./cmd/defilade-manager` 使用 `v版本号-dev`。普通推送和手动运行追加提交 SHA 前八位。正式发布标签必须与 `v` 加 `VERSION` 完全一致。

GitHub Actions 的 Manager 工作流执行 Windows 与 Linux x64 测试、便携包构建、解压校验和原生窗口截图。下载 `Windows-版本号-amd64`、`Linux-版本号-amd64` 获取构建包，`Windows-UI`、`Linux-UI` 获取截图。检查窗口中文字、按钮和目录栏，检查摘要中的压缩包和程序体积。

只有推送严格的 `v主版本.次版本.补丁` 标签（例如 `v2.0.0`）才发布。两个平台都通过后，发布任务复核并使用当次压缩包与合并的 `SHA256SUMS.txt`，不覆盖已有不同内容。仅给审查过的提交打标签。不要给尚未完成真实游戏兼容性验证的开发版本打正式标签。

发布前自动将完整 `CHANGELOG.md` 写回默认分支（需允许 GitHub Actions 推送），并用当前版本的变更创建 Release。普通推送和手动构建不会写回。重跑不会覆盖已有 Release 的说明。日志按正式标签版本号排序，收录上一正式标签至当前标签的非合并提交，跳过机器人更新日志的提交。`tag` 和 `release` 提交归入「发布」。已知作者显示为 `@用户名`，其他作者保留 Git 署名。提交末尾的 `Co-authored-by` 署名显示为 `(Co-authored: 姓名)`，不展示邮箱。

更新日志的版本日期取标签对应提交的北京时间。Release 正文末尾另列创建发布前的北京时间（UTC+8）。GitHub 页面顶部的时间由平台显示。

本地预览需完整 Git 历史和标签，使用 PowerShell 7.4 或更高版本：`pwsh -File scripts/generate-changelog.ps1 -Tag v2.3.1 -Notes notes.md -OutputPath preview.md`。

客户端直接查询官方 MOD 仓库的 GitHub Releases。保持 ZIP 模板与 `catalog.go` 一致，提供 API 2 `plugin.json`、`main.gd` 和匹配的版本号。上传 `SHA256SUMS.txt`。不要把版本检查所依赖的文件放在公共镜像上。

DFL 更新：审核上游固定提交及所需文件，修改 `internal/catalog/dfl.json`，同步原版兼容性信息，记录各文件原始字节 SHA256，递增 revision。先在分支 Actions 验证，再合入 main。文件白名单或 API 变化须同步更新客户端。没有自动追踪上游主分支、定时打包或独立签名服务。
