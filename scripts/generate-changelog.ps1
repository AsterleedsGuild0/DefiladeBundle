param(
    [Parameter(Mandatory)][string]$Tag,
    [Parameter(Mandatory)][string]$Notes,
    [string]$OutputPath = 'CHANGELOG.md'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$number = '(?:0|[1-9][0-9]*)'
$tags = @(git tag --sort=version:refname | Where-Object { $_ -cmatch "^v$number\.$number\.$number$" })
if ($Tag -cnotin $tags) { throw "正式标签不存在：$Tag" }

$users = @{ '233' = '233Official'; 'azmiao' = 'azmiao'; 'ParticleG' = 'ParticleG' }
$groups = [ordered]@{
    '✨ 新功能' = 'feat'
    '🐛 Bug修复' = 'fix', 'patch'
    '🚀 性能优化' = 'perf'
    '🎨 代码重构' = 'refactor'
    '💄 样式' = 'style'
    '🥚 格式化' = 'format'
    '📚 文档' = 'docs'
    '🧹 日常维护' = 'chore'
    '🧩 修改依赖' = 'deps', 'build'
    '🧪 测试' = 'test'
    '📌 发布' = 'tag', 'release'
    '🔧 配置文件' = 'config'
    '⚙️ 持续集成' = 'ci'
    '🔁 还原提交' = 'revert'
    '🚧 进行中' = 'wip'
    '其他变更' = @()
}
$categories = @{}
foreach ($title in $groups.Keys) {
    foreach ($kind in $groups[$title]) { $categories[$kind] = $title }
}

function Get-Section([string]$Version, [string]$Previous) {
    $ref = "refs/tags/$Version"
    $timestamp = git show -s --format=%ct "$ref^{commit}" --
    $date = [DateTimeOffset]::FromUnixTimeSeconds($timestamp).ToOffset([TimeSpan]::FromHours(8)).ToString('yyyy-MM-dd')
    $range = if ($Previous) { "refs/tags/$Previous..$ref" } else { $ref }
    $entries = @{}
    $format = '%s%x00%an%x00%ae%x00%(trailers:key=Co-authored-by,valueonly,unfold,separator=%x00)'
    foreach ($row in (git log --encoding=UTF-8 --no-merges "--format=$format" $range --)) {
        $subject, $author, $email, $trailers = $row.Split([char]0)
        if ($author -eq 'github-actions[bot]' -and $subject -match '^(?:chore(?:🔧)?:\s*)?(?:更新|Update) CHANGELOG$') { continue }
        $category = if ($subject -match '^Revert "') { $categories['revert'] } else { '其他变更' }
        if ($subject -match '^([a-zA-Z]+)\s*[^a-zA-Z0-9_\s(:]*(?:\(([^)]+)\))?\s*:\s*(.+)$') {
            $kind, $scope, $summary = $Matches[1], $Matches[2], $Matches[3]
            if ($categories.ContainsKey($kind)) {
                $category = $categories[$kind]
                $subject = if ($scope) { "*($scope)* $summary" } else { $summary }
            }
        }
        $login = $users[$author]
        if ($email -match '^(?:[0-9]+\+)?([a-z0-9-]+(?:\[bot\])?)@users\.noreply\.github\.com$') {
            $login = $Matches[1]
        }
        if ($login) { $author = "@$login" }
        $coauthors = foreach ($trailer in $trailers) {
            if ($trailer -match '^(.+?)\s*<[^<>]+>$') { $Matches[1] }
        }
        if ($coauthors) { $author += " (Co-authored: $($coauthors -join ', '))" }
        if (!$entries.ContainsKey($category)) { $entries[$category] = [Collections.Generic.List[string]]::new() }
        $entries[$category].Add("- $subject $author")
    }
    "## $($Version.Substring(1)) ($date)"
    if (!$entries.Count) { "`n无其他变更。" }
    foreach ($title in $groups.Keys) {
        if ($entries.ContainsKey($title)) {
            "`n### $title`n"
            $entries[$title]
        }
    }
}

$sections = for ($i = $tags.Count - 1; $i -ge 0; $i--) {
    $previous = if ($i -gt 0) { $tags[$i - 1] }
    $section = (Get-Section $tags[$i] $previous) -join "`n"
    if ($tags[$i] -ceq $Tag) { [IO.File]::WriteAllText($Notes, "$section`n") }
    $section
}
[IO.File]::WriteAllText($OutputPath, "# 更新日志`n`n$($sections -join "`n`n")`n")
