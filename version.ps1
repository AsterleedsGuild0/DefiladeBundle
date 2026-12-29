function Get-BundleTag([string]$Line, [string]$LastTag, [string]$Previous, [string]$Current) {
    if (!$LastTag) { return "v$Line.0" }
    if ($LastTag -cnotmatch '^v(\d+\.\d+)\.(\d+)$' -or !$Previous) { throw 'Invalid previous release' }
    if ($Previous -ceq $Current) { return }
    if ([version]$Line -lt [version]$Matches[1]) { throw 'Cannot decrease versionLine' }
    if ($Line -ne $Matches[1]) { return "v$Line.0" }
    return "v$Line.$([int]$Matches[2] + 1)"
}
