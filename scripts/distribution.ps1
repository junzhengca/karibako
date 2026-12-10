[Diagnostics.CodeAnalysis.SuppressMessageAttribute('PSUseDeclaredVarsMoreThanAssignments', 'ReleaseFiles', Justification = 'Read by the scripts that dot-source this file.')]
param()

# Shared by the source build and the per-user release installer.
$ReleaseFiles = @('apks.sha256', 'distribution.ps1', 'guestbridge', 'guestbridge.exe', 'install-qemu.ps1', 'install.ps1', 'karibako.exe', 'setup.md', 'THIRD-PARTY.txt')

function Read-Checksums([string]$Manifest) {
    $entries = [ordered]@{}
    foreach ($line in Get-Content -LiteralPath $Manifest) {
        if ($line -cnotmatch '^([a-fA-F0-9]{64})  ([A-Za-z0-9][A-Za-z0-9_.+-]*)$') {
            throw "Invalid SHA-256 entry in $Manifest"
        }
        $name = $Matches[2]
        if ($entries.Contains($name)) { throw "Duplicate filename in $Manifest ($name)" }
        $entries.Add($name, $Matches[1])
    }
    if (!$entries.Count) { throw "Empty checksum manifest $Manifest" }
    return $entries
}

function Assert-FileDigest([string]$Path, [string]$Hash, [string]$Algorithm = 'SHA256') {
    if ((Get-FileHash -LiteralPath $Path -Algorithm $Algorithm -ErrorAction Stop).Hash -ne $Hash) {
        throw "$Algorithm mismatch for $Path"
    }
}

function Install-VerifiedApks([string]$Manifest, [string]$Destination, [string]$Source, [switch]$Offline) {
    $ProgressPreference = 'SilentlyContinue'
    $null = [IO.Directory]::CreateDirectory($Destination)
    $entries = Read-Checksums $Manifest
    foreach ($name in $entries.Keys) {
        if (!$name.EndsWith('.apk')) { throw "Invalid APK filename $name" }
        $target = Join-Path $Destination $name
        if (Test-Path -LiteralPath $target -PathType Leaf) {
            Assert-FileDigest $target $entries[$name]
            continue
        }
        $temp = Join-Path $Destination ('.apk-' + [Guid]::NewGuid())
        try {
            if ($Source) {
                Copy-Item -LiteralPath (Join-Path $Source $name) -Destination $temp
            } elseif ($Offline) {
                throw "Offline setup needs $name in -ApkSource or $Destination"
            } else {
                Invoke-WebRequest -UseBasicParsing -TimeoutSec 120 -Uri "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/$name" -OutFile $temp
            }
            if ((Get-FileHash -LiteralPath $temp).Hash -ne $entries[$name]) { throw "SHA256 mismatch for $name" }
            [IO.File]::Move($temp, $target)
        } finally {
            [IO.File]::Delete($temp)
        }
    }
}

function New-StagingDirectory([string]$Parent) {
    $null = [IO.Directory]::CreateDirectory($Parent)
    $path = Join-Path $Parent ('.karibako-stage-' + [Guid]::NewGuid())
    return (New-Item -Type Directory -Path $path -ErrorAction Stop).FullName
}

function Remove-StagingDirectory([string]$Parent, [string]$Path) {
    if (!(Test-Path -LiteralPath $Path)) { return }
    $item = Get-Item -LiteralPath $Path -Force
    if (!$item.PSIsContainer -or $item.Parent.FullName -ne (Get-Item -LiteralPath $Parent).FullName -or
        $item.Name -notmatch '^\.karibako-stage-[a-f0-9-]{36}$' -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "Unexpected staging directory $Path"
    }
    Remove-Item -LiteralPath $item.FullName -Recurse -Force
}
