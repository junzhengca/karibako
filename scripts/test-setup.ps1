# Offline smoke tests for an unpacked release. No administrator rights or network required.
[CmdletBinding()]
param([string]$ReleaseZip)
$ErrorActionPreference = 'Stop'
$tempRoot = [IO.Path]::GetTempPath()
$fixture = Join-Path $tempRoot ("karibako-setup-test-" + [Guid]::NewGuid())
$null = New-Item -Type Directory -Path $fixture
try {
    $source = New-Item -Type Directory -Path (Join-Path $fixture 'apk source')
    $package = New-Item -Type Directory -Path (Join-Path $fixture 'unpacked')
    $installRoot = Join-Path $fixture 'installed'
    if ($ReleaseZip) {
        Expand-Archive -LiteralPath $ReleaseZip -DestinationPath $package.FullName
        if (!$env:KARIBAKO_TEST_APKS) { throw 'Set KARIBAKO_TEST_APKS to the verified APK cache.' }
        $source = Get-Item -LiteralPath $env:KARIBAKO_TEST_APKS
    } else {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'distribution.ps1') -Destination $package.FullName
        foreach ($name in 'karibako.exe', 'guestbridge', 'setup.md', 'THIRD-PARTY.txt', 'install-qemu.ps1') {
            Set-Content -LiteralPath (Join-Path $package.FullName $name) -Value "fixture $name"
        }
        $apk = Join-Path $source.FullName 'sample-1.0-r0.apk'
        Set-Content -LiteralPath $apk -Value 'offline package'
        Set-Content -LiteralPath (Join-Path $package.FullName 'apks.sha256') -Value "$((Get-FileHash -LiteralPath $apk).Hash)  sample-1.0-r0.apk"
        $manifest = Get-ChildItem -LiteralPath $package.FullName -File | ForEach-Object {
            "$((Get-FileHash -LiteralPath $_.FullName).Hash)  $($_.Name)"
        }
        Set-Content -LiteralPath (Join-Path $package.FullName 'SHA256SUMS') -Value $manifest
    }
    $installer = Join-Path $package.FullName 'install.ps1'
    & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline
    & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline
    $installed = @(Get-ChildItem -LiteralPath $installRoot -Directory)
    if ($installed.Count -ne 1) { throw 'Expected one complete installation after reopening the same release.' }
    foreach ($file in 'karibako.exe', 'guestbridge', 'THIRD-PARTY.txt') {
        $before = Get-FileHash -LiteralPath (Join-Path $package.FullName $file)
        $after = Get-FileHash -LiteralPath (Join-Path $installed[0].FullName $file)
        if ($before.Hash -ne $after.Hash) { throw "Changed $file" }
    }
    foreach ($line in Get-Content -LiteralPath (Join-Path $package.FullName 'apks.sha256')) {
        $hash, $name = $line -split '  '
        $after = Get-FileHash -LiteralPath (Join-Path $installed[0].FullName "apks/$name")
        if ($hash -ne $after.Hash) { throw "Changed $name" }
    }
    $damagedRoot = Join-Path $fixture 'bad-install'
    Add-Content -LiteralPath (Join-Path $package.FullName 'guestbridge') -Value 'damaged'
    $rejected = $false
    try { & $installer -InstallRoot $damagedRoot -Offline }
    catch { if ($_.Exception.Message -notmatch 'guestbridge') { throw }; $rejected = $true }
    if (!$rejected) { throw 'Installed a damaged release.' }
    if (Test-Path $damagedRoot) {
        if (@(Get-ChildItem -LiteralPath $damagedRoot -Force).Count) { throw 'Left a partial installation.' }
    }
    if (!$ReleaseZip) {
        . (Join-Path $PSScriptRoot 'distribution.ps1')
        Set-Content -LiteralPath $apk -Value 'damaged package'
        $rejected = $false
        try { Install-VerifiedApks -Manifest (Join-Path $package.FullName 'apks.sha256') -Destination (Join-Path $fixture 'new-apks') -Source $source.FullName -Offline }
        catch { if ($_.Exception.Message -notmatch 'sample-1.0-r0.apk') { throw }; $rejected = $true }
        if (!$rejected) { throw 'Accepted a damaged offline APK.' }
        $rejected = $false
        try { & (Join-Path $PSScriptRoot 'install-qemu.ps1') -Installer $apk -InstallRoot (Join-Path $fixture 'qemu') }
        catch { if ($_.Exception.Message -notmatch 'SHA-512') { throw }; $rejected = $true }
        if (!$rejected) { throw 'Accepted a damaged QEMU installer.' }
    }
    Write-Host 'Windows release setup checks passed.'
} finally {
    if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($fixture)) -eq $tempRoot.TrimEnd('\')) {
        Remove-Item -LiteralPath $fixture -Recurse -Force
    }
}
