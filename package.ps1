#requires -Version 7.0
param([switch]$SkipPublished)
$ErrorActionPreference = 'Stop'
$rev = '1e32ee15feaec4dc143664135f4a7bb984679136'
$dll = 'libgodotsteam.windows.template_release.x86_64.dll'
$config = Get-Content "$PSScriptRoot/bundle.json" -Raw | ConvertFrom-Json -AsHashtable
$components = $config.mods
if (!$components -or $config.versionLine -notmatch '^(0|[1-9]\d*)\.(0|[1-9]\d*)$') { throw 'Invalid bundle.json' }
if ($components | Group-Object id | Where-Object Count -gt 1) { throw 'Duplicate plugin id' }
. "$PSScriptRoot/version.ps1"
function Releases($repo) {
    $json = gh api --paginate "repos/$repo/releases?per_page=100" --jq '.[] | select(.draft == false) | {tag_name,published_at,html_url,prerelease,assets:[.assets[] | {name,digest}]}'
    if ($LASTEXITCODE) { throw "Cannot list $repo releases" }
    foreach ($line in $json) { $line | ConvertFrom-Json }
}
$bundleRepo = 'AsterleedsGuild0/DefiladeBundle'
$notes = @('下载 **DefiladeBundle-v版本号.zip**，不要下载 Source code。请先阅读[安装说明](https://github.com/AsterleedsGuild0/DefiladeBundle/blob/main/INSTALL.md)。', '', '适配 Windows Steam v0.1.281。含预发布插件，未验证跨机器联机。', '', '## 包含内容', '', "- [DFL](https://github.com/Tr-st-n/T-Defilade-Mods/commit/$rev)")
foreach ($c in $components) {
    if ($c.id -notmatch '^[a-z0-9_-]+$' -or $c.repo -notmatch '^[\w.-]+/[\w.-]+$' -or $c.archive -cnotmatch '^[\w.-]*\{tag\}[\w.-]*\.zip$') { throw 'Invalid mod configuration' }
    $r = Releases $c.repo | Sort-Object published_at -Descending | Select-Object -First 1
    $c.tag = $r.tag_name
    if ($c.tag -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$') { throw "Invalid release: $($c.repo)" }
    $c.zip = $c.archive.Replace('{tag}', $c.tag)
    $c.digest = ($r.assets | Where-Object name -CEQ $c.zip).digest
    if (!$c.digest) { throw "Missing asset or digest: $($c.zip)" }
    $notes += "- [$($c.repo) $($c.tag)]($($r.html_url))"
}
$versions = [ordered]@{ dfl = $rev; installer = $config.installerVersion; mods = @($components | Sort-Object id | ForEach-Object { "$($_.repo):$($_.id)@$($_.tag)" }) }
$manifest = $versions | ConvertTo-Json -Compress
$latest = Releases $bundleRepo | Where-Object { !$_.prerelease } | Sort-Object published_at -Descending | Select-Object -First 1
$previous = $null
if ($latest) {
    $previous = gh release download $latest.tag_name -R $bundleRepo -p versions.json -O -
    if ($LASTEXITCODE) { throw 'Cannot read previous versions.json' }
}
$tag = Get-BundleTag $config.versionLine $latest.tag_name $previous $manifest
if (!$tag) {
    if ($SkipPublished) { Write-Host "No version changes: $($latest.tag_name)"; return }
    $tag = $latest.tag_name
}
$notes[0] = $notes[0].Replace('v版本号', $tag)
$out = "$PSScriptRoot/archive"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$stage = "$tmp/bundle"
try {
    New-Item -ItemType Directory -Force $out, "$stage/dfl/plugins", "$stage/docs" | Out-Null
    git clone -q --no-checkout https://github.com/Tr-st-n/T-Defilade-Mods.git "$tmp/source"
    if ($LASTEXITCODE) { throw 'DFL download failed' }
    git -C "$tmp/source" -c core.autocrlf=false checkout -q $rev -- packages/core/files LICENSE
    if ($LASTEXITCODE) { throw 'DFL checkout failed' }
    $core = "$tmp/source/packages/core/files"
    if ((Get-FileHash "$core/$dll").Hash -ne '55F0291CB5DB3ACDF8F57B837BF2332F3E26AF5407CF5812D0FA62BDABD56EE7') { throw 'Unexpected DFL DLL' }
    Copy-Item "$core/$dll", "$PSScriptRoot/INSTALL.md", "$PSScriptRoot/LICENSE" $stage
    [IO.File]::WriteAllText("$stage/version.txt", "$tag`n")
    [IO.File]::WriteAllText("$stage/mods.txt", ($components.id -join "`n") + "`n")
    foreach ($ext in 'bat','ps1','sh') {
        Copy-Item "$PSScriptRoot/installer/DefiladeBundle.$ext" $stage
    }
    Copy-Item "$tmp/source/LICENSE" "$stage/docs/DFL-LICENSE"
    Copy-Item "$core/dfl/*" "$stage/dfl"
    & "$PSScriptRoot/register-game.ps1" -Loader "$stage/dfl"
    foreach ($c in $components) {
        $dir = "$tmp/$($c.id)"
        gh release download $c.tag -R $c.repo -p $c.zip -p SHA256SUMS.txt -D $dir
        if ($LASTEXITCODE) { throw "Download failed: $($c.zip)" }
        $zip = "$dir/$($c.zip)"
        $hash = (Get-FileHash $zip).Hash.ToLowerInvariant()
        if ($c.digest -cne "sha256:$hash" -or (Get-Content "$dir/SHA256SUMS.txt") -cnotcontains "$hash  $($c.zip)") { throw "Checksum mismatch: $zip" }
        [IO.Compression.ZipFile]::ExtractToDirectory($zip, "$dir/files")
        $plugin = "$dir/files/dfl/plugins/$($c.id)"
        $meta = Get-Content "$plugin/plugin.json" -Raw | ConvertFrom-Json
        if ($meta.id -cne $c.id -or $meta.api -ne 2 -or "v$($meta.version)" -cne $c.tag -or !(Test-Path "$plugin/main.gd")) { throw "Invalid plugin: $zip" }
        Copy-Item $plugin "$stage/dfl/plugins" -Recurse
        if (!$c.files.LICENSE -and (Test-Path "$dir/files/LICENSE")) {
            Copy-Item "$dir/files/LICENSE" "$stage/docs/$($c.id)-LICENSE"
        }
        if (Test-Path "$dir/files/INSTALL.md") { Copy-Item "$dir/files/INSTALL.md" "$stage/docs/$($c.id).md" }
        if ($c.files) {
            foreach ($item in $c.files.GetEnumerator()) {
                foreach ($path in $item.Key, $item.Value) {
                    if ($path -notmatch '^[\w.-]+(/[\w.-]+)*$' -or $path.Split('/') -contains '..') { throw "Invalid path: $path" }
                }
                $dest = "$stage/$($item.Value)"
                [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($dest)) | Out-Null
                [IO.File]::Copy("$dir/files/$($item.Key)", $dest)
            }
        }
    }
    [IO.File]::WriteAllText("$out/versions.json", $manifest)
    $notes | Set-Content "$stage/VERSIONS.md"
    $name = "DefiladeBundle-$tag.zip"
    [IO.Compression.ZipFile]::CreateFromDirectory($stage, "$tmp/$name")
    Move-Item "$tmp/$name" "$out/$name" -Force
    $sum = (Get-FileHash "$out/$name").Hash.ToLowerInvariant()
    [IO.File]::WriteAllText("$out/SHA256SUMS.txt", "$sum  $name`n")
    Copy-Item "$stage/VERSIONS.md" "$out/notes.md"
    if ($env:GITHUB_OUTPUT) { "tag=$tag" >> $env:GITHUB_OUTPUT }
    Write-Host "$sum  $name"
} finally {
    if (Test-Path $tmp) { Remove-Item $tmp -Recurse -Force }
}
