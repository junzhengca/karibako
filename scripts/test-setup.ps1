# Offline smoke tests for an unpacked release. No administrator rights or network required.
[CmdletBinding()]
param([string]$ReleaseZip, [string]$ExpectedVersion)
$ErrorActionPreference = 'Stop'
function Write-FixtureManifest([string]$Directory) {
    $manifest = Get-ChildItem -LiteralPath $Directory -File | Where-Object Name -ne 'SHA256SUMS' | ForEach-Object {
        "$((Get-FileHash -LiteralPath $_.FullName).Hash)  $($_.Name)"
    }
    Set-Content -LiteralPath (Join-Path $Directory 'SHA256SUMS') -Value $manifest
}
$tempRoot = [IO.Path]::GetTempPath()
$fixture = Join-Path $tempRoot ("karibako-setup-test-" + [Guid]::NewGuid())
$null = New-Item -Type Directory -Path $fixture
try {
    $source = New-Item -Type Directory -Path (Join-Path $fixture 'apk source')
    $package = New-Item -Type Directory -Path (Join-Path $fixture 'unpacked')
    $installRoot = Join-Path $fixture 'installed'
    if ($ReleaseZip) {
        $sidecar = (Get-Content -Raw -LiteralPath "$ReleaseZip.sha256").TrimEnd()
        $zipHash = (Get-FileHash -LiteralPath $ReleaseZip).Hash
        if ($sidecar -ne "$zipHash  $([IO.Path]::GetFileName($ReleaseZip))") { throw 'Release ZIP checksum mismatch' }
        Expand-Archive -LiteralPath $ReleaseZip -DestinationPath $package.FullName
        if (!$env:KARIBAKO_TEST_APKS) { throw 'Set KARIBAKO_TEST_APKS to the verified APK cache.' }
        $source = Get-Item -LiteralPath $env:KARIBAKO_TEST_APKS
    } else {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'distribution.ps1') -Destination $package.FullName
        foreach ($name in 'karibako.exe', 'guestbridge', 'guestbridge.exe', 'setup.md', 'THIRD-PARTY.txt', 'install-qemu.ps1') {
            Set-Content -LiteralPath (Join-Path $package.FullName $name) -Value "fixture $name"
        }
        $apk = Join-Path $source.FullName 'sample-1.0-r0.apk'
        Set-Content -LiteralPath $apk -Value 'offline package'
        Set-Content -LiteralPath (Join-Path $package.FullName 'apks.sha256') -Value "$((Get-FileHash -LiteralPath $apk).Hash)  sample-1.0-r0.apk"
        Write-FixtureManifest $package.FullName
    }
    $installer = Join-Path $package.FullName 'install.ps1'
    $exe = & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline
    $reopened = & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline
    if ($exe -ne $reopened -or !(Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'Installer returned an incorrect executable path.' }
    if ($ExpectedVersion) {
        if (!$ReleaseZip) { throw '-ExpectedVersion requires a release ZIP' }
        $version = & $exe version
        if ($LASTEXITCODE -ne 0 -or $version -cne $ExpectedVersion) { throw "Installed CLI version mismatch (got '$version')" }
    }
    $installed = @(Get-ChildItem -LiteralPath $installRoot -Directory)
    if ($installed.Count -ne 1) { throw 'Expected one complete installation after reopening the same release.' }
    foreach ($file in 'karibako.exe', 'guestbridge', 'guestbridge.exe', 'THIRD-PARTY.txt') {
        $before = Get-FileHash -LiteralPath (Join-Path $package.FullName $file)
        $after = Get-FileHash -LiteralPath (Join-Path $installed[0].FullName $file)
        if ($before.Hash -ne $after.Hash) { throw "Changed $file" }
    }
    foreach ($line in Get-Content -LiteralPath (Join-Path $package.FullName 'apks.sha256')) {
        $hash, $name = $line -split '  '
        $after = Get-FileHash -LiteralPath (Join-Path $installed[0].FullName "apks/$name")
        if ($hash -ne $after.Hash) { throw "Changed $name" }
    }
    if (!$ReleaseZip) {
        $firstManifest = Join-Path $installed[0].FullName 'SHA256SUMS'
        Set-Content -LiteralPath $firstManifest -Value 'damaged installed manifest'
        $rejected = $false
        try { & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline }
        catch { if ($_.Exception.Message -notmatch 'SHA256SUMS') { throw }; $rejected = $true }
        if (!$rejected) { throw 'Reopened installation with a damaged installed manifest.' }
        Copy-Item -LiteralPath (Join-Path $package.FullName 'SHA256SUMS') -Destination $firstManifest -Force

        Set-Content -LiteralPath (Join-Path $package.FullName 'setup.md') -Value 'upgraded fixture'
        Write-FixtureManifest $package.FullName
        $upgraded = & $installer -InstallRoot $installRoot -ApkSource $source.FullName -Offline
        if ($upgraded -eq $exe -or !(Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'Upgrade must preserve the previous release.' }
        $oldGuide = Get-Content -LiteralPath (Join-Path (Split-Path -Parent $exe) 'setup.md')
        $newGuide = Get-Content -LiteralPath (Join-Path (Split-Path -Parent $upgraded) 'setup.md')
        if ($oldGuide -ne 'fixture setup.md' -or $newGuide -ne 'upgraded fixture') { throw 'Existing release changed during upgrade.' }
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
        $qemuRoot = Join-Path $fixture 'incomplete qemu'
        $qemuDir = [IO.Directory]::CreateDirectory((Join-Path $qemuRoot '11.1.0-20260811'))
        Set-Content -LiteralPath (Join-Path $qemuDir.FullName 'qemu-system-x86_64.exe') -Value 'fixture'
        $rejected = $false
        try { & (Join-Path $PSScriptRoot 'install-qemu.ps1') -InstallRoot $qemuRoot }
        catch { if ($_.Exception.Message -notmatch 'qemu-img') { throw }; $rejected = $true }
        if (!$rejected) { throw 'Reused a QEMU installation with a missing disk utility.' }
    }
    Write-Host 'Windows release setup checks passed.'
} finally {
    if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($fixture)) -eq $tempRoot.TrimEnd('\')) {
        Remove-Item -LiteralPath $fixture -Recurse -Force
    }
}
