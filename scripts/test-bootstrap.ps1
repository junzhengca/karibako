# Exercise the public bootstrap with local release fixtures and a private PATH.
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$bootstrap = Join-Path (Split-Path -Parent $PSScriptRoot) 'install.ps1'
if (!(Test-Path -LiteralPath $bootstrap)) { throw 'The public Windows bootstrap is missing.' }
$release = [regex]::Match((Get-Content -Raw -LiteralPath $bootstrap), '(?m)^\s*\$tag = ''([A-Za-z0-9.+_-]+)''\r?$')
if (!$release.Success) { throw 'The public Windows bootstrap is missing its release pin.' }
. $bootstrap

# Each tag sorts before the next one, including the tags from before SemVer.
$tags = 'v0.1-alpha', 'v0.1.0-preview.1', 'v0.2-beta', 'v1.0.0-alpha', 'v1.0.0-alpha.1', 'v1.0.0-alpha.beta',
    'v1.0.0-beta', 'v1.0.0-beta.2', 'v1.0.0-beta.11', 'v1.0.0-rc.1', 'v1.0.0', 'v1.0.1', 'v1.10.0'
for ($i = 1; $i -lt $tags.Count; $i++) {
    if ((Compare-KaribakoVersion $tags[$i - 1] $tags[$i]) -ne -1 -or (Compare-KaribakoVersion $tags[$i] $tags[$i - 1]) -ne 1) {
        throw "Expected $($tags[$i - 1]) < $($tags[$i])."
    }
}
if ((Compare-KaribakoVersion 'v0.1' 'v0.1.0') -ne 0 -or $null -ne (Compare-KaribakoVersion 'v1.0.0' 'dev')) { throw 'Unexpected version equality.' }

$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
$fixture = New-Item -Type Directory -Path (Join-Path $tempRoot ('karibako-bootstrap-test-' + [guid]::NewGuid()))
$originalPath = $env:Path
$originalLocal = $env:LOCALAPPDATA
$originalPrograms = $env:ProgramFiles
$originalQemu = $env:KARIBAKO_QEMU_DIR
try {
    $env:LOCALAPPDATA = $fixture.FullName
    $env:ProgramFiles = $fixture.FullName
    $env:KARIBAKO_QEMU_DIR = $fixture.FullName
    foreach ($app in 'qemu-system-x86_64.exe', 'qemu-img.exe', 'git.exe', 'ssh.exe') {
        Set-Content -LiteralPath (Join-Path $fixture.FullName $app) -Value 'present'
    }
    $env:Path = "$($fixture.FullName);$([Environment]::SystemDirectory)"
    $installRoot = Join-Path $env:LOCALAPPDATA 'Programs\Karibako'
    $userPath = '%USERPROFILE%\bin;C:\other\windows-amd64-aaaaaaaaaaaaaaaa'
    # Only the user's registry and environment broadcast are substituted.
    function Set-KaribakoUserEnvironment($Root, $Bin, $Qemu) {
        $script:userPath = Get-KaribakoPath $script:userPath $Root $Bin
    }
    $package = New-Item -Type Directory -Path (Join-Path $fixture.FullName 'package')
    $assets = New-Item -Type Directory -Path (Join-Path $fixture.FullName 'assets')
    $archiveName = 'karibako-windows-amd64.zip'
    $archive = Join-Path $assets.FullName $archiveName
    Set-Content -LiteralPath (Join-Path $package.FullName 'install.ps1') -Value @'
param($InstallRoot)
$id = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'id')
$dir = [IO.Directory]::CreateDirectory((Join-Path $InstallRoot "windows-amd64-$id"))
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'karibako.cmd') -Destination $dir.FullName -Force
Join-Path $dir.FullName 'karibako.cmd'
'@
    $cliScript = @'
@echo off
if "%*"=="version" (echo RELEASE_VERSION& exit /b 0)
if "%~1"=="upgrade-check" exit /b COMPATIBILITY_STATUS
if "%*"=="doctor --json" (echo {"whpx":true,"problems":[]}& exit /b 0)
if "%*"=="image pull" (echo pulled>"%LOCALAPPDATA%\image-pulled"& exit /b 0)
if not "%*"=="doctor --boot-test" exit /b 47
if not exist "%LOCALAPPDATA%\image-pulled" exit /b 49
if exist "%LOCALAPPDATA%\boot-fails" exit /b 48
echo passed>"%LOCALAPPDATA%\guest-booted"
exit /b 0
'@
    function Write-Release([string]$Id, [int]$CompatibilityStatus = 0) {
        $fixtureScript = $cliScript.Replace('RELEASE_VERSION', $release.Groups[1].Value)
        Set-Content -LiteralPath (Join-Path $package.FullName 'karibako.cmd') -Value $fixtureScript.Replace('COMPATIBILITY_STATUS', [string]$CompatibilityStatus)
        Set-Content -LiteralPath (Join-Path $package.FullName 'id') -Value $Id
        Compress-Archive -Path (Join-Path $package.FullName '*') -DestinationPath $archive -Force
        Set-Content -LiteralPath "$archive.sha256" -Value "$((Get-FileHash -LiteralPath $archive).Hash)  $archiveName"
        # Fixtures are unsigned, so trust each one by digest as a source build would.
        $env:KARIBAKO_UNSIGNED_ARCHIVE_SHA256 = (Get-FileHash -LiteralPath $archive).Hash
    }
    function Expect-SetupError([string]$Pattern) {
        try { Install-Karibako -AssetDirectory $assets.FullName }
        catch { if ($_.Exception.Message -notmatch $Pattern) { throw }; return }
        throw "Setup should have failed ($Pattern)."
    }

    $a = 'aaaaaaaaaaaaaaaa'
    $b = 'bbbbbbbbbbbbbbbb'
    Write-Release $a
    $env:KARIBAKO_UNSIGNED_ARCHIVE_SHA256 = $null
    Expect-SetupError 'signature check needs karibako.sigstore.json'
    Write-Release $a
    Set-Content -LiteralPath "$archive.sha256" -Value "$(('0' * 64))  $archiveName"
    Expect-SetupError 'SHA-256'
    Set-Content -LiteralPath "$archive.sha256" -Value "$((Get-FileHash -LiteralPath $archive).Hash)  different.zip"
    Expect-SetupError 'SHA-256'
    if (@(Get-ChildItem -LiteralPath $installRoot -Directory | Where-Object { $_.Name -like 'windows-amd64-*' }).Count) {
        throw 'Unverified code ran.'
    }
    Write-Release $a
    Install-Karibako -AssetDirectory $assets.FullName
    $first = Join-Path $installRoot "windows-amd64-$a"
    $other = '%USERPROFILE%\bin;C:\other\windows-amd64-aaaaaaaaaaaaaaaa'
    if ($userPath -cne "$first;$other" -or !(Test-Path (Join-Path $env:LOCALAPPDATA 'guest-booted'))) {
        throw 'Verified installation failed to activate after the boot test.'
    }
    $script:userPath = "%LOCALAPPDATA%\Programs\Karibako\windows-amd64-$a;$other"
    $previousPath = $env:Path
    Write-Release $b 50
    Expect-SetupError 'rejected this data home'
    if ($env:Path -cne $previousPath -or $userPath -notlike "*$a;$other") {
        throw 'Compatibility refusal displaced the previous CLI.'
    }
    Write-Release $b
    Set-Content -LiteralPath (Join-Path $env:LOCALAPPDATA 'boot-fails') -Value '1'
    Expect-SetupError 'boot-test'
    if ($env:Path -cne $previousPath -or $userPath -notlike "*$a;$other" -or
        (Get-Command karibako.cmd -CommandType Application | Select-Object -First 1).Source -ne (Join-Path $first 'karibako.cmd')) {
        throw 'Failed upgrade displaced the previous CLI.'
    }
    [IO.File]::Delete((Join-Path $env:LOCALAPPDATA 'boot-fails'))
    Install-Karibako -AssetDirectory $assets.FullName
    Install-Karibako -AssetDirectory $assets.FullName
    $second = Join-Path $installRoot "windows-amd64-$b"
    if ($userPath -cne "$second;$other" -or ($env:Path -split ';') -contains $first -or
        @($env:Path -split ';' | Where-Object { $_ -eq $second }).Count -ne 1 -or
        !(Test-Path -LiteralPath (Join-Path $first 'karibako.cmd'))) {
        throw 'Upgrade or repeat installation damaged PATH or the previous release.'
    }
    # An interrupted setup can leave the pinned QEMU extraction before saving its path.
    $env:KARIBAKO_QEMU_DIR = $null
    $qemuCache = [IO.Directory]::CreateDirectory((Join-Path $fixture.FullName 'Programs\Karibako-QEMU\11.1.0-20260811'))
    $firmware = $qemuCache.CreateSubdirectory('share')
    Set-Content -LiteralPath (Join-Path $firmware.FullName 'bios-256k.bin') -Value 'present'
    foreach ($file in 'qemu-system-x86_64.exe', 'qemu-img.exe') {
        [IO.File]::Move((Join-Path $fixture.FullName $file), (Join-Path $qemuCache.FullName $file))
    }
    function Install-WinGetTool($Name, $Id, $Locations) {
        if ($Name -eq '7z.exe') { throw 'Tried to install 7-Zip even though QEMU was already extracted.' }
        Find-Application $Name $Locations
    }
    Install-Karibako -AssetDirectory $assets.FullName
    if ($env:KARIBAKO_QEMU_DIR -ne $qemuCache.FullName) { throw 'Did not recover the existing QEMU installation.' }
    $history = Get-ChildItem -LiteralPath (Join-Path $installRoot 'install-history') -Directory
    $states = @($history | ForEach-Object { Get-Content -LiteralPath (Join-Path $_.FullName 'status') })
    foreach ($status in 'verification=passed','verification=failed','activation=activated','activation=failed') {
        if ($states -notcontains $status) { throw "Installation history is missing $status." }
    }
    Write-Host 'Windows bootstrap checks passed.'
} finally {
    $env:Path = $originalPath
    $env:LOCALAPPDATA = $originalLocal
    $env:ProgramFiles = $originalPrograms
    $env:KARIBAKO_QEMU_DIR = $originalQemu
    $env:KARIBAKO_UNSIGNED_ARCHIVE_SHA256 = $null
    if ($fixture.Parent.FullName -eq $tempRoot -and $fixture.Name -match '^karibako-bootstrap-test-[a-f0-9-]{36}$') {
        Remove-Item -LiteralPath $fixture.FullName -Recurse -Force
    }
}
