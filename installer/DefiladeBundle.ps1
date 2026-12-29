#requires -Version 5.1
param([ValidateSet('install','uninstall','restore')][string]$Action, [string]$Game)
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
Write-Host "Defilade 整合包管理工具`n游戏目录：$Game"
if (!$Action) {
    Write-Host "[1] 安装或更新整合包`n[2] 卸载整合包的 MOD，保留 DFL 和配置`n[3] 完全卸载并恢复原版游戏`n[0] 退出"
    switch (Read-Host '请选择') {
        '1' { $Action = 'install' }
        '2' { $Action = 'uninstall' }
        '3' { $Action = 'restore' }
        '0' { exit 0 }
        default { exit 1 }
    }
}
if (Get-Process Defilade -ErrorAction SilentlyContinue) { throw '请先关闭游戏。' }
$root = "$Game/dfl"
if ($PSScriptRoot -eq $Game -or $PSScriptRoot.StartsWith("$Game\", [StringComparison]::OrdinalIgnoreCase)) { throw '请在游戏目录外解压。' }
$name = 'libgodotsteam.windows.template_release.x86_64.dll'
$dll = "$Game/$name"
$backup = "$Game/libgodotsteam.beforedfl.dll"
$hash = '55F0291CB5DB3ACDF8F57B837BF2332F3E26AF5407CF5812D0FA62BDABD56EE7'
$original = '6535AF56D325AF0FFF52DBB5DE3703D110BB430FDEF4E3026D7ECE617270E530'
$save = "$Game/DefiladeBundle-backup-$([guid]::NewGuid().ToString('N'))"
$ids = @(Get-Content -LiteralPath "$PSScriptRoot/mods.txt" -Encoding UTF8)
if (!$ids.Count -or ($ids -notmatch '^[a-z0-9_-]+$').Count) { throw '整合包插件清单无效。' }
if ($Action -eq 'restore') {
    if (!(Exists $backup) -or (Digest $backup) -ne $original -or (Digest $dll) -ne $hash) { throw '缺少有效原版备份或 DLL 已更改，未执行恢复。请用 Steam 验证游戏文件。' }
    $others = @(Get-ChildItem -LiteralPath "$root/plugins" -Directory -Force -ErrorAction SilentlyContinue | Where-Object { $_.Name -notin $ids })
    if ($others.Count) {
        Write-Host "以下其他插件也将停用并移入备份：$($others.Name -join ', ')"
        if ((Read-Host '输入 YES 继续，直接回车取消') -cne 'YES') { return }
    }
    MakeDir $save
    [IO.File]::Replace($backup, $dll, "$save/$name")
    if (Exists $root) { Move-Item -LiteralPath $root -Destination "$save/dfl" }
    Write-Host "已恢复原版。备份：$save"
    return
}
if ($Action -eq 'install') {
    if ((Digest "$PSScriptRoot/$name") -ne $hash) { throw '整合包 DLL 校验失败。' }
    foreach ($id in $ids) {
        if (!(Exists "$PSScriptRoot/dfl/plugins/$id/plugin.json") -or !(Exists "$PSScriptRoot/dfl/plugins/$id/main.gd")) { throw "插件不完整：$id" }
    }
    if (!(Exists $root)) {
        if ((Exists $backup) -or (Digest $dll) -ne $original) { throw '原版 DLL 不匹配或存在旧备份，已停止。' }
        $stage = "$save-install"
        MakeDir $stage
        Copy-Item -LiteralPath "$PSScriptRoot/dfl" -Destination "$stage/dfl" -Recurse
        Copy-Item -LiteralPath "$PSScriptRoot/$name" -Destination $stage
        Move-Item -LiteralPath "$stage/dfl" -Destination $root
        try { [IO.File]::Replace("$stage/$name", $dll, $backup) }
        catch { Move-Item -LiteralPath $root -Destination "$stage/dfl"; throw }
        [IO.Directory]::Delete($stage)
        Write-Host '安装完成。'
        return
    }
    if (!(Exists "$root/core.gd") -or (Digest $dll) -ne $hash) { throw '无法确认已有 DFL 版本，请按说明手动安装。' }
    MakeDir "$root/plugins"
    foreach ($file in Get-ChildItem -LiteralPath "$PSScriptRoot/dfl" -Filter '*.json' -File) {
        if (!(Exists "$root/$($file.Name)")) { Copy-Item -LiteralPath $file.FullName -Destination $root }
    }
}
foreach ($id in $ids) {
    $target = "$root/plugins/$id"
    if (Exists $target) {
        MakeDir "$save/plugins"
        Move-Item -LiteralPath $target -Destination "$save/plugins/$id"
    }
    if ($Action -eq 'install') { Copy-Item -LiteralPath "$PSScriptRoot/dfl/plugins/$id" -Destination $target -Recurse }
}
if ($Action -eq 'install') { Write-Host '安装完成。' } else { Write-Host '整合包 MOD 已移除，保留 DFL 和配置。' }
if (Exists $save) { Write-Host "备份：$save" }
