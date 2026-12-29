#requires -Version 5.1
param([ValidateSet('install','uninstall')][string]$Action, [string]$Game)
$ErrorActionPreference = 'Stop'
if (!$Action) {
    switch (Read-Host '1 安装或更新，2 卸载（请先关闭游戏）') {
        '1' { $Action = 'install' }
        '2' { $Action = 'uninstall' }
        default { exit 1 }
    }
}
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
if (!(Test-Path -LiteralPath "$Game/Defilade.exe") -or (Get-Process Defilade -ErrorAction SilentlyContinue)) { throw '请选择正确的游戏目录并关闭游戏。' }
$root = "$Game/dfl"
$state = "$Game/.DefiladeBundle"
$name = 'libgodotsteam.windows.template_release.x86_64.dll'
$dll = "$Game/$name"
$backup = "$Game/libgodotsteam.beforedfl.dll"
$hash = '55F0291CB5DB3ACDF8F57B837BF2332F3E26AF5407CF5812D0FA62BDABD56EE7'
$original = '6535AF56D325AF0FFF52DBB5DE3703D110BB430FDEF4E3026D7ECE617270E530'
function Digest($path) {
    $stream = [IO.File]::OpenRead($path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '') }
    finally { $stream.Dispose(); $sha.Dispose() }
}
function Exists($path) { Test-Path -LiteralPath $path }
function MakeDir($path) { [IO.Directory]::CreateDirectory($path) | Out-Null }
$save = "$Game/DefiladeBundle-backup-$([guid]::NewGuid().ToString('N'))"
if ($Action -eq 'install') {
    $plugins = @(Get-ChildItem -LiteralPath "$PSScriptRoot/dfl/plugins" -Directory)
    if (!$plugins.Count -or (Digest "$PSScriptRoot/$name") -ne $hash) { throw '请完整解压整合包。' }
    if ((Get-Item -LiteralPath "$PSScriptRoot/dfl").FullName -eq (Get-Item -LiteralPath $root -ErrorAction SilentlyContinue).FullName) { throw '请在游戏目录外解压。' }
    if (!(Exists $root)) {
        if ((Exists $backup) -or (Exists $state) -or (Digest $dll) -ne $original) { throw '原版 DLL 不匹配或存在旧备份，已停止。' }
        MakeDir "$state/plugins"
        Copy-Item -LiteralPath $dll -Destination $backup
        try {
            Copy-Item -LiteralPath "$PSScriptRoot/dfl" -Destination $root -Recurse
            Copy-Item -LiteralPath "$PSScriptRoot/$name" -Destination $dll -Force
            MakeDir "$state/loader"
            foreach ($p in $plugins) { MakeDir "$state/plugins/$($p.Name)" }
        } catch {
            Copy-Item -LiteralPath $backup -Destination $dll -Force
            throw
        }
    } else {
        if (!(Exists "$root/core.gd") -or (Digest $dll) -ne $hash) { throw '无法确认已有 DFL 版本，请按说明手动安装。' }
        MakeDir "$state/plugins"
        MakeDir "$root/plugins"
        foreach ($p in $plugins) {
            $target = "$root/plugins/$($p.Name)"
            $record = "$state/plugins/$($p.Name)"
            if (Exists $target) {
                if (!(Exists $record)) {
                    MakeDir $record
                    Move-Item -LiteralPath $target -Destination "$record/original"
                } else {
                    MakeDir $save
                    Move-Item -LiteralPath $target -Destination "$save/$($p.Name)"
                }
            }
            MakeDir $record
            Copy-Item -LiteralPath $p.FullName -Destination $target -Recurse
        }
        foreach ($file in Get-ChildItem -LiteralPath "$PSScriptRoot/dfl" -Filter '*.json' -File) {
            if (!(Exists "$root/$($file.Name)")) { Copy-Item -LiteralPath $file.FullName -Destination $root }
        }
    }
    Write-Host "安装完成：$Game"
} else {
    if (!(Exists "$state/plugins")) { throw '未找到脚本安装记录，请按说明手动卸载。' }
    $owned = Exists "$state/loader"
    if ($owned -and ((Digest $dll) -ne $hash -or (Digest $backup) -ne $original)) { throw '游戏或备份 DLL 已改变，已停止。' }
    MakeDir "$save/plugins"
    foreach ($p in Get-ChildItem -LiteralPath "$state/plugins" -Directory) {
        $target = "$root/plugins/$($p.Name)"
        if (Exists $target) { Move-Item -LiteralPath $target -Destination "$save/plugins/$($p.Name)" }
        if (Exists "$($p.FullName)/original") { Move-Item -LiteralPath "$($p.FullName)/original" -Destination $target }
    }
    if ($owned -and !(Get-ChildItem -LiteralPath "$root/plugins" -Force -Directory)) {
        Copy-Item -LiteralPath $backup -Destination $dll -Force
        Move-Item -LiteralPath $root -Destination "$save/dfl"
        Move-Item -LiteralPath $backup -Destination $save
    }
    Move-Item -LiteralPath $state -Destination "$save/state"
    Write-Host "卸载完成，备份保留在 $save"
}
