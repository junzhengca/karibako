# Run from the verified, extracted Karibako Windows release ZIP.
[CmdletBinding()]
param(
    [string]$InstallRoot = (Join-Path $env:LOCALAPPDATA 'Programs\Karibako'),
    [string]$ApkSource,
    [switch]$Offline
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'distribution.ps1')
$manifest = Join-Path $PSScriptRoot 'SHA256SUMS'
$entries = Read-Checksums $manifest
if (Compare-Object ($ReleaseFiles | Sort-Object) ($entries.Keys | Sort-Object)) { throw 'Incomplete release manifest' }
foreach ($name in $ReleaseFiles) { Assert-FileDigest (Join-Path $PSScriptRoot $name) $entries[$name] }

$InstallRoot = [IO.Path]::GetFullPath($InstallRoot)
$manifestHash = (Get-FileHash -LiteralPath $manifest).Hash
$id = $manifestHash.Substring(0, 16).ToLowerInvariant()
$destination = Join-Path $InstallRoot "windows-amd64-$id"
if (!(Test-Path -LiteralPath $destination)) {
    $stage = New-StagingDirectory $InstallRoot
    try {
        foreach ($name in $ReleaseFiles + 'SHA256SUMS') {
            Copy-Item -LiteralPath (Join-Path $PSScriptRoot $name) -Destination $stage
        }
        foreach ($name in $ReleaseFiles) { Assert-FileDigest (Join-Path $stage $name) $entries[$name] }
        Install-VerifiedApks -Manifest (Join-Path $stage 'apks.sha256') -Destination (Join-Path $stage 'apks') -Source $ApkSource -Offline:$Offline
        try { [IO.Directory]::Move($stage, $destination) }
        catch [IO.IOException] { if (!(Test-Path -LiteralPath $destination -PathType Container)) { throw } }
    } finally {
        Remove-StagingDirectory $InstallRoot $stage
    }
}
Assert-FileDigest (Join-Path $destination 'SHA256SUMS') $manifestHash
foreach ($name in $ReleaseFiles) { Assert-FileDigest (Join-Path $destination $name) $entries[$name] }
$apks = Read-Checksums (Join-Path $destination 'apks.sha256')
foreach ($name in $apks.Keys) { Assert-FileDigest (Join-Path $destination "apks/$name") $apks[$name] }
Write-Host "Installed Karibako in $destination"
# Emit the executable path so callers can use '& $karibako doctor'.
Join-Path $destination 'karibako.exe'
