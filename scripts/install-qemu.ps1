# Extract the checksum-pinned Windows build without running the upstream installer.
[CmdletBinding()]
param(
    [string]$Installer,
    [string]$SevenZip,
    [string]$InstallRoot = (Join-Path $env:LOCALAPPDATA 'Programs\Karibako-QEMU')
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
. (Join-Path $PSScriptRoot 'distribution.ps1')
function Assert-QemuFiles([string]$Directory) {
    foreach ($file in 'qemu-system-x86_64.exe', 'qemu-img.exe', 'share/bios-256k.bin') {
        if (!(Test-Path -LiteralPath (Join-Path $Directory $file) -PathType Leaf)) { throw "QEMU installation $Directory lacks $file" }
    }
}
$InstallRoot = [IO.Path]::GetFullPath($InstallRoot)
$destination = Join-Path $InstallRoot '11.1.0-20260811'
if (!(Test-Path -LiteralPath $destination)) {
    $stage = New-StagingDirectory $InstallRoot
    try {
        if (!$Installer) {
            $Installer = Join-Path $stage 'download.exe'
            $publisher = 'https://qemu.weilnetz.de/w64/2026/qemu-w64-setup-20260811.exe'
            $archive = 'https://web.archive.org/web/20261130024255id_/https://qemu.weilnetz.de/w64/2026/qemu-w64-setup-20260811.exe'
            try {
                Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -TimeoutSec 600 -Uri $publisher -OutFile $Installer
            } catch {
                $publisherError = $_.Exception.Message
                Write-Host 'The QEMU publisher download failed. Trying the archived copy.'
                try {
                    Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -TimeoutSec 600 -Uri $archive -OutFile $Installer
                } catch {
                    throw "Could not download QEMU from the publisher ($publisherError) or the archive ($($_.Exception.Message))."
                }
            }
        }
        $expected = '5bcf9eed634e8575a37b74f445af41a2fe4106da512d0c30c368301d4c105037fdfab40a5287367a28a957624cddebbc8c07e16c88ab6634f554cdf3d16bf543'
        if ((Get-FileHash -LiteralPath $Installer -Algorithm SHA512).Hash -ne $expected) { throw "QEMU installer SHA-512 mismatch for $Installer" }
        $Installer = (Get-Item -LiteralPath $Installer).FullName
        if (!$SevenZip) {
            $SevenZip = (Get-Command 7z.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
            if (!$SevenZip) { $SevenZip = Join-Path $env:ProgramFiles '7-Zip\7z.exe' }
        }
        if (!(Test-Path -LiteralPath $SevenZip -PathType Leaf)) { throw 'Install 7-Zip or specify -SevenZip with the path to 7z.exe.' }
        $unpacked = Join-Path $stage 'qemu'
        & $SevenZip x -y "-o$unpacked" $Installer | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "7-Zip extraction failed ($LASTEXITCODE)" }
        Assert-QemuFiles $unpacked
        try { [IO.Directory]::Move($unpacked, $destination) }
        catch [IO.IOException] { if (!(Test-Path -LiteralPath $destination -PathType Container)) { throw } }
    } finally {
        Remove-StagingDirectory $InstallRoot $stage
    }
}
Assert-QemuFiles $destination
Write-Host "QEMU directory for KARIBAKO_QEMU_DIR is $destination"
$destination
