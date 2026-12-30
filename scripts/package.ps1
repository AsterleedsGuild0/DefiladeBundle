#requires -Version 7.0
param([Parameter(Mandatory)][string]$Version)
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true') { throw '仅在 GitHub Actions 打包。' }
$name = "DefiladeModManager-$Version-windows-amd64.zip"
New-Item -ItemType Directory release, smoke | Out-Null
Compress-Archive -Path dist/DefiladeModManager.exe, LICENSE -DestinationPath "release/$name" -CompressionLevel Optimal
$sha = (Get-FileHash "release/$name").Hash.ToLowerInvariant()
[IO.File]::WriteAllText("release/SHA256SUMS.txt", "$sha  $name`n")
Expand-Archive "release/$name" smoke
if ((Get-FileHash dist/DefiladeModManager.exe).Hash -ne (Get-FileHash smoke/DefiladeModManager.exe).Hash) { throw 'EXE mismatch' }
$zip = (Get-Item "release/$name").Length
$exe = (Get-Item smoke/DefiladeModManager.exe).Length
if ($zip -gt 10MB) { Write-Warning 'ZIP exceeds 10 MiB' }
Push-Location smoke
try {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $app = Start-Process ./DefiladeModManager.exe -ArgumentList '--ci-capture' -PassThru -RedirectStandardError window.log
    if (!$app.WaitForExit(30000)) { $app.Kill(); Get-Content window.log; throw 'Window startup timed out' }
    if ($app.ExitCode -ne 0) { Get-Content window.log; throw "Window capture exit $($app.ExitCode)" }
    Add-Type -AssemblyName System.Drawing
    $icon = [Drawing.Icon]::ExtractAssociatedIcon((Resolve-Path DefiladeModManager.exe).Path)
    if (!$icon) { throw 'Missing executable icon' }
    $icon.Dispose()
    if (@(Get-ChildItem window*.png).Count -ne 7) { throw 'Missing UI captures' }
    $image = [Drawing.Bitmap]::new((Resolve-Path window.png).Path)
    try {
        $colors = [Collections.Generic.HashSet[int]]::new()
        for ($x = 0; $x -lt $image.Width; $x += 5) {
            for ($y = 0; $y -lt $image.Height; $y += 5) { [void]$colors.Add($image.GetPixel($x,$y).ToArgb()) }
        }
        if ($colors.Count -lt 8) { throw 'Blank window' }
    } finally { $image.Dispose() }
    $summary = "Windows $Version — EXE: $exe bytes; ZIP: $zip bytes; capture: $($timer.ElapsedMilliseconds) ms; SHA256: $sha"
    Write-Host $summary
    $summary >> $env:GITHUB_STEP_SUMMARY
} finally { Pop-Location }
