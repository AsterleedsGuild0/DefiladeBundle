#requires -Version 5.1
param([ValidateSet('install','uninstall','restore','reports')][string]$Action, [string]$Game)
$ErrorActionPreference = 'Stop'
function Find-Games($steam) {
    if (!$steam) { return }
    $vdf = "$steam/steamapps/libraryfolders.vdf"
    $libraries = @($steam)
    if (Test-Path -LiteralPath $vdf -PathType Leaf) {
        foreach ($line in Get-Content -LiteralPath $vdf -Encoding UTF8) {
            if ($line -match '^\s*"path"\s+"([^"]+)"') { $libraries += $Matches[1].Replace('\\','\') }
        }
    }
    foreach ($lib in $libraries) {
        $apps = "$lib/steamapps"
        $manifest = "$apps/appmanifest_5246700.acf"
        $folder = 'Defilade'
        if (Test-Path -LiteralPath $manifest -PathType Leaf) {
            foreach ($line in Get-Content -LiteralPath $manifest -Encoding UTF8) {
                if ($line -match '^\s*"installdir"\s+"([^"/\\]+)"') { $folder = $Matches[1]; break }
            }
        }
        $candidate = "$apps/common/$folder"
        if (Test-Path -LiteralPath "$candidate/Defilade.exe" -PathType Leaf) {
            (Get-Item -LiteralPath $candidate).FullName
        }
    }
}
if (!$Game) {
    $steam = (Get-ItemProperty 'HKCU:\Software\Valve\Steam' -ErrorAction SilentlyContinue).SteamPath
    if (!$steam) { $steam = (Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Valve\Steam' -ErrorAction SilentlyContinue).InstallPath }
    $games = @(Find-Games $steam | Sort-Object -Unique)
    if ($games.Count -eq 1) { $Game = $games[0] }
    else {
        $games | ForEach-Object { Write-Host $_ }
        $Game = (Read-Host '输入 Defilade.exe 所在文件夹').Trim('"')
        if (!$Game) { exit 1 }
    }
}
$Game = (Resolve-Path -LiteralPath $Game).Path
function Exists($path) { Test-Path -LiteralPath $path }
function MakeDir($path) { [IO.Directory]::CreateDirectory($path) | Out-Null }
function Digest($path) {
    $stream = [IO.File]::OpenRead($path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '') }
    finally { $stream.Dispose(); $sha.Dispose() }
}
if (!(Test-Path -LiteralPath "$Game/Defilade.exe" -PathType Leaf)) { throw '请选择正确的游戏目录。' }
$root = "$Game/dfl"
$state = "$Game/.DefiladeBundle"
$history = "$state/versions.txt"
$name = 'libgodotsteam.windows.template_release.x86_64.dll'
$dll = "$Game/$name"
$backup = "$Game/libgodotsteam.beforedfl.dll"
$hash = '55F0291CB5DB3ACDF8F57B837BF2332F3E26AF5407CF5812D0FA62BDABD56EE7'
$original = '6535AF56D325AF0FFF52DBB5DE3703D110BB430FDEF4E3026D7ECE617270E530'
$version = [IO.File]::ReadAllText("$PSScriptRoot/version.txt").Trim()
$pattern = '^v[0-9]+\.[0-9]+\.[0-9]+$'
if ($version -cnotmatch $pattern) { throw '整合包版本无效，请重新解压。' }
Write-Host "Defilade 整合包 $version`n游戏目录：$Game"
if (!$Action) {
    Write-Host "[1] 安装或更新整合包`n[2] 卸载整合包的 MOD，保留 DFL 和配置`n[3] 完全卸载并恢复原版游戏`n[4] 打开战报分析工具`n[0] 退出，不改动任何文件。"
    switch (Read-Host '请输入数字并按回车') {
        '1' { $Action = 'install' }
        '2' { $Action = 'uninstall' }
        '3' { $Action = 'restore' }
        '4' { $Action = 'reports' }
        '0' { exit 0 }
        default { exit 1 }
    }
}
$page = 'BattleReports.html'
$report = "$Game/$page"
if ($Action -eq 'reports') {
    if (!(Test-Path -LiteralPath $report -PathType Leaf)) { throw '未找到战报页面，请先选择 1 安装或更新整合包。' }
    Start-Process -FilePath $report
    return
}
if (Get-Process Defilade -ErrorAction SilentlyContinue) { throw '请先关闭游戏。' }
if ($PSScriptRoot -eq $Game -or $PSScriptRoot.StartsWith("$Game\", [StringComparison]::OrdinalIgnoreCase)) { throw '请在游戏目录外解压。' }
function Read-Mods($dir) {
    $list = [IO.File]::ReadAllLines("$dir/mods.txt")
    if (!$list.Count -or ($list -notmatch '^[a-z0-9_-]+$').Count) { throw '插件清单无效。' }
    $list
}
function Check-Directory($path) {
    if ((Exists $path) -and ((Get-Item -Force -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "不能操作链接目录：$path" }
}
Check-Directory $state
Check-Directory $root
Check-Directory "$root/plugins"
Check-Directory $dll
Check-Directory $backup
Check-Directory $report
if (Test-Path -LiteralPath $report -PathType Container) { throw '战报路径被文件夹占用，未修改游戏。' }
$reportOrigin = $null
function Restore-Report {
    if (!$reportOrigin -or !(Exists "$state/report-installed.txt")) { return }
    if ((Exists $report) -and (Digest $report) -ne [IO.File]::ReadAllText("$state/report-installed.txt").Trim()) {
        throw '战报页面已被修改，请先移走 BattleReports.html，再卸载。'
    }
    if (Exists "$reportOrigin/$page") {
        [IO.File]::Copy("$reportOrigin/$page", $report, $true)
    } elseif (Exists $report) {
        Remove-Item -LiteralPath $report
    }
    Remove-Item -LiteralPath "$state/report-installed.txt"
}
$versions = @()
$firstMod = @{}
if (Exists $state) {
    if (!(Exists $history)) { throw '发现旧版或不完整的 .DefiladeBundle。请先将它移到游戏目录外妥善保存。' }
    $versions = [IO.File]::ReadAllLines($history)
    if (!$versions.Count -or ($versions -cnotmatch $pattern).Count) { throw '备份记录无效，已停止。' }
    foreach ($v in $versions) {
        $dir = "$state/$v"
        Check-Directory $dir
        if (!$reportOrigin -and (Exists "$dir/report.txt")) {
            $reportOrigin = $dir
            $prior = [IO.File]::ReadAllText("$dir/report.txt").Trim()
            if ($prior -ne '-' -and (Digest "$dir/$page") -ne $prior) { throw '战报页面备份校验失败，已停止。' }
        }
        if ($Action -ne 'uninstall' -and (Digest "$dir/$name") -notin @($original,$hash)) { throw "备份 DLL 校验失败：$v" }
        foreach ($id in Read-Mods $dir) {
            if (!$firstMod.ContainsKey($id)) { $firstMod[$id] = $dir }
        }
        foreach ($id in [IO.File]::ReadAllLines("$dir/existing.txt")) {
            if ($id -notmatch '^[a-z0-9_-]+$' -or !(Test-Path -LiteralPath "$dir/plugins/$id" -PathType Container)) { throw '插件备份不完整，已停止。' }
        }
    }
}
if ($Action -ne 'install') {
    if (!$versions.Count) { throw '没有找到本工具的备份，未改动游戏。手动安装的旧版请按 INSTALL.md 卸载。' }
    foreach ($id in $firstMod.Keys) { Check-Directory "$root/plugins/$id" }
    if ($Action -eq 'uninstall') {
        Restore-Report
        foreach ($id in $firstMod.Keys) {
            $target = "$root/plugins/$id"
            if (Exists $target) { Remove-Item -LiteralPath $target -Recurse -Force }
        }
        Write-Host '整合包 MOD 已移除。已保留 DFL、配置和备份。以后可以选 1 重装，或选 3 恢复原版。'
        return
    }
    $first = "$state/$($versions[0])"
    $source = "$first/$name"
    $fresh = (Digest $source) -eq $original
    if (!$fresh) { $source = $backup }
    if (!(Exists $source) -or (Digest $source) -ne $original) { throw '找不到有效的原版 DLL 备份。未修改游戏，可选 2 仅卸载 MOD。' }
    if ((Digest $dll) -ne $hash) { throw '游戏 DLL 已更改，无法安全还原。备份已保留。' }
    if ((Exists $backup) -and (Digest $backup) -ne $original) { throw '游戏目录的原版 DLL 备份已更改，已停止。' }
    if (Exists "$root/plugins") {
        foreach ($p in Get-ChildItem -Force -LiteralPath "$root/plugins" -Directory) {
            if (!$firstMod.ContainsKey($p.Name)) { throw "发现其他插件 $($p.Name)。为避免使它失效，已停止。请选择 2 保留 DFL。" }
        }
    }
    Restore-Report
    foreach ($id in $firstMod.Keys) {
        $target = "$root/plugins/$id"
        $saved = "$($firstMod[$id])/plugins/$id"
        if (Exists $target) { Remove-Item -LiteralPath $target -Recurse -Force }
        if (Exists $saved) { MakeDir "$root/plugins"; Copy-Item -LiteralPath $saved -Destination $target -Recurse -Force }
    }
    foreach ($v in $versions) {
        foreach ($line in [IO.File]::ReadAllLines("$state/$v/added.txt")) {
            if ($line -notmatch '^([0-9a-f]{64}) ([a-z0-9_.-]+)$') { throw '新增文件记录无效。' }
            $path = "$root/$($Matches[2])"
            if ((Exists $path) -and (Digest $path) -eq $Matches[1]) { Remove-Item -LiteralPath $path -Force }
        }
    }
    if ($fresh) {
        foreach ($path in @("$root/plugins", $root)) {
            if ((Exists $path) -and !(Get-ChildItem -LiteralPath $path -Force)) { [IO.Directory]::Delete($path) }
        }
    }
    [IO.File]::Copy($source, $dll, $true)
    if ((Digest $dll) -ne $original) { throw '还原失败，备份已保留。' }
    if (Exists $backup) { Remove-Item -LiteralPath $backup }
    foreach ($v in $versions) { Remove-Item -LiteralPath "$state/$v" -Recurse -Force }
    Remove-Item -LiteralPath $history
    if (!(Get-ChildItem -LiteralPath $state -Force)) { [IO.Directory]::Delete($state) }
    Write-Host '已恢复原版 DLL，游戏不再加载 MOD。安装前已有的插件文件和改过的配置已保留。'
    return
}
$ids = @(Read-Mods $PSScriptRoot)
$hasPage = Test-Path -LiteralPath "$PSScriptRoot/$page" -PathType Leaf
if ('battle_reports' -in $ids -and !$hasPage) { throw '缺少 BattleReports.html，请完整解压整合包。' }
foreach ($id in $ids) {
    Check-Directory "$root/plugins/$id"
    if (!(Exists "$PSScriptRoot/dfl/plugins/$id/plugin.json") -or !(Exists "$PSScriptRoot/dfl/plugins/$id/main.gd")) { throw "插件不完整：$id" }
}
if ((Digest "$PSScriptRoot/$name") -ne $hash) { throw '整合包 DLL 校验失败。' }
$fresh = (Digest $dll) -eq $original
if ($fresh) {
    if ($versions.Count -or (Exists $backup) -or (Exists "$root/core.gd") -or (Exists "$root/plugins")) { throw '发现旧版加载器或备份，未覆盖原文件。' }
} elseif ((Digest $dll) -ne $hash -or !(Exists "$root/core.gd")) { throw '无法确认已有 DFL 版本，请按说明手动安装。' }
$dir = "$state/$version"
if ($versions.Count -and [version]($version.Substring(1)) -lt [version]($versions[-1].Substring(1))) { throw '请使用最新整合包，不支持直接降级。' }
if ($version -in $versions -and (Digest "$dir/mods.txt") -ne (Digest "$PSScriptRoot/mods.txt")) { throw '同一版本的插件清单不一致，已停止。' }
if ($version -notin $versions) {
    if (Exists $dir) { throw "发现未完成的备份：$dir" }
    MakeDir $dir
    Copy-Item -LiteralPath $dll -Destination $dir
    Copy-Item -LiteralPath "$PSScriptRoot/mods.txt" -Destination $dir
    $existing = foreach ($id in $ids) {
        if (Exists "$root/plugins/$id") {
            MakeDir "$dir/plugins"
            Copy-Item -LiteralPath "$root/plugins/$id" -Destination "$dir/plugins/$id" -Recurse -Force
            $id
        }
    }
    $added = foreach ($file in Get-ChildItem -File -LiteralPath "$PSScriptRoot/dfl") {
        if (($fresh -or $file.Name -eq 'dynamic_teams.json') -and !(Exists "$root/$($file.Name)")) { "$(Digest $file.FullName) $($file.Name)" }
    }
    [IO.File]::WriteAllText("$dir/existing.txt", ($existing -join "`n"))
    [IO.File]::WriteAllText("$dir/added.txt", ($added -join "`n"))
    if ($hasPage) {
        $prior = '-'
        if (Exists $report) {
            [IO.File]::Copy($report, "$dir/$page")
            $prior = Digest "$dir/$page"
        }
        [IO.File]::WriteAllText("$dir/report.txt", $prior)
    }
    [IO.File]::AppendAllText($history, "$version`n")
}
MakeDir "$root/plugins"
foreach ($line in [IO.File]::ReadAllLines("$dir/added.txt")) {
    if ($line -notmatch '^([0-9a-f]{64}) ([a-z0-9_.-]+)$') { throw '新增文件记录无效。' }
    $file = $Matches[2]
    if (!(Exists "$root/$file")) { Copy-Item -LiteralPath "$PSScriptRoot/dfl/$file" -Destination $root }
}
foreach ($id in $ids) {
    $target = "$root/plugins/$id"
    if (Exists $target) { Remove-Item -LiteralPath $target -Recurse -Force }
    Copy-Item -LiteralPath "$PSScriptRoot/dfl/plugins/$id" -Destination $target -Recurse
}
if ($fresh) {
    Copy-Item -LiteralPath $dll -Destination $backup
    Copy-Item -LiteralPath "$PSScriptRoot/$name" -Destination $dll -Force
}
if ($hasPage) {
    [IO.File]::Copy("$PSScriptRoot/$page", $report, $true)
    [IO.File]::WriteAllText("$state/report-installed.txt", (Digest $report))
}
Write-Host "安装完成。卸载时需要此备份，请勿删除：$dir"
