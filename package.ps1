#requires -Version 7.0
param([switch]$SkipPublished)
$ErrorActionPreference = 'Stop'
$rev = '1e32ee15feaec4dc143664135f4a7bb984679136'
$dll = 'libgodotsteam.windows.template_release.x86_64.dll'
$components = @(
    @{repo='DefiladeMutiPlayer'; prefix='DefiladeMultiPlayer'; id='dynamic_teams'},
    @{repo='DefiladeOptimizer'; prefix='DefiladeOptimizer'; id='defilade_optimizer'},
    @{repo='Defilade-AAR'; prefix='BattleReports'; id='battle_reports'}
)
function Releases($repo) {
    $json = gh api --paginate "repos/AsterleedsGuild0/$repo/releases?per_page=100" --jq '.[] | select(.draft == false) | {tag_name,published_at,html_url,assets:[.assets[] | {name,digest}]}'
    if ($LASTEXITCODE) { throw "Cannot list $repo releases" }
    foreach ($line in $json) { $line | ConvertFrom-Json }
}
$notes = @('Windows Steam v0.1.281 · 未验证真实跨机器联机。首次安装请先备份原版 DLL，更新请保留个人配置。默认启用 `dfl/ANY_VERSION`，删除该文件可恢复游戏版本校验。', '', "- [DFL](https://github.com/Tr-st-n/T-Defilade-Mods/commit/$rev)")
foreach ($c in $components) {
    $r = Releases $c.repo | Sort-Object published_at -Descending | Select-Object -First 1
    $c.tag = $r.tag_name
    if ($c.tag -cnotmatch '^v[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$') { throw "Invalid release: $($c.repo)" }
    $c.zip = "$($c.prefix)-$($c.tag).zip"
    $c.digest = ($r.assets | Where-Object name -CEQ $c.zip).digest
    if (!$c.digest) { throw "Missing asset or digest: $($c.zip)" }
    $notes += "- [$($c.repo) $($c.tag)]($($r.html_url))"
}
$tag = 'v1-' + ($components.tag -join '-')
if ($SkipPublished -and ((Releases 'DefiladeBundle').tag_name -contains $tag)) { Write-Host "Already published: $tag"; return }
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
    Copy-Item "$core/$dll", "$PSScriptRoot/INSTALL.md" $stage
    Copy-Item "$tmp/source/LICENSE" "$stage/docs/DFL-LICENSE"
    Copy-Item "$core/dfl/*" "$stage/dfl"
    & "$PSScriptRoot/register-game.ps1" -Loader "$stage/dfl"
    foreach ($c in $components) {
        $dir = "$tmp/$($c.id)"
        gh release download $c.tag -R "AsterleedsGuild0/$($c.repo)" -p $c.zip -p SHA256SUMS.txt -D $dir
        if ($LASTEXITCODE) { throw "Download failed: $($c.zip)" }
        $zip = "$dir/$($c.zip)"
        $hash = (Get-FileHash $zip).Hash.ToLowerInvariant()
        if ($c.digest -cne "sha256:$hash" -or (Get-Content "$dir/SHA256SUMS.txt") -cnotcontains "$hash  $($c.zip)") { throw "Checksum mismatch: $zip" }
        [IO.Compression.ZipFile]::ExtractToDirectory($zip, "$dir/files")
        $plugin = "$dir/files/dfl/plugins/$($c.id)"
        $meta = Get-Content "$plugin/plugin.json" -Raw | ConvertFrom-Json
        if ($meta.id -cne $c.id -or $meta.api -ne 2 -or "v$($meta.version)" -cne $c.tag -or !(Test-Path "$plugin/main.gd")) { throw "Invalid plugin: $zip" }
        Copy-Item $plugin "$stage/dfl/plugins" -Recurse
        Copy-Item "$dir/files/INSTALL.md" "$stage/docs/$($c.id).md"
        $notes += "  - SHA-256: $hash"
    }
    Copy-Item "$tmp/dynamic_teams/files/dfl/dynamic_teams.json" "$stage/dfl"
    Copy-Item "$tmp/dynamic_teams/files/LICENSE" "$stage/docs/DynamicTeams-LICENSE"
    Copy-Item "$tmp/battle_reports/files/BattleReports.html" $stage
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
