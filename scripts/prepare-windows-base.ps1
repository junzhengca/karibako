# Prepare a Windows base qcow2 image for Karibako on a Windows 11 x64 host.
#
# Supply an official Microsoft Windows Evaluation ISO (for example Windows 11
# Enterprise Evaluation or Windows Server Evaluation) and the Red Hat VirtIO
# drivers ISO (virtio-win.iso). When installation finishes and the VM powers
# off, this script writes the base qcow2 into KARIBAKO_HOME\images\ and prints
# the SHA-256 [guest] stanza for karibako.toml.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$WindowsISO,

    [Parameter(Mandatory = $true)]
    [string]$VirtioISO,

    [string]$OutputName = 'windows-eval.qcow2',
    [ValidateRange(20, 128)]
    [int]$DiskGiB = 64,
    [ValidateRange(2048, 65536)]
    [int]$MemoryMiB = 4096,
    [ValidateRange(2, 32)]
    [int]$CPUs = 4,
    [string]$QemuDir = $env:KARIBAKO_QEMU_DIR,
    [string]$KaribakoHome = $(if ($env:KARIBAKO_HOME) { $env:KARIBAKO_HOME } else { Join-Path $env:LOCALAPPDATA 'Karibako' }),
    [switch]$Display
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

if ($env:OS -ne 'Windows_NT' -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') {
    throw 'Run scripts/prepare-windows-base.ps1 on Windows x64.'
}
if ($OutputName -notmatch '^[A-Za-z0-9][A-Za-z0-9._-]*\.qcow2$') {
    throw "OutputName must be a simple .qcow2 filename (got '$OutputName')."
}
$WindowsISO = (Resolve-Path -LiteralPath $WindowsISO).Path
$VirtioISO = (Resolve-Path -LiteralPath $VirtioISO).Path

function Resolve-QemuDir([string]$Hint) {
    $candidates = @($Hint)
    $onPath = Get-Command qemu-system-x86_64.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($onPath) { $candidates += Split-Path -Parent $onPath.Source }
    $candidates += (Join-Path $env:ProgramFiles 'qemu')
    $localQemu = Join-Path $env:LOCALAPPDATA 'Programs\Karibako-QEMU'
    if (Test-Path -LiteralPath $localQemu -PathType Container) {
        $candidates += @(Get-ChildItem -LiteralPath $localQemu -Directory | Sort-Object LastWriteTimeUtc -Descending | ForEach-Object FullName)
    }
    foreach ($dir in $candidates) {
        if ($dir -and
            (Test-Path -LiteralPath (Join-Path $dir 'qemu-system-x86_64.exe') -PathType Leaf) -and
            (Test-Path -LiteralPath (Join-Path $dir 'qemu-img.exe') -PathType Leaf) -and
            (Test-Path -LiteralPath (Join-Path $dir 'share\edk2-x86_64-code.fd') -PathType Leaf) -and
            (Test-Path -LiteralPath (Join-Path $dir 'share\edk2-i386-vars.fd') -PathType Leaf)) {
            return (Resolve-Path -LiteralPath $dir).Path
        }
    }
    throw 'Cannot locate QEMU with UEFI firmware (edk2-x86_64-code.fd and edk2-i386-vars.fd). Set -QemuDir or KARIBAKO_QEMU_DIR.'
}

$QemuDir = Resolve-QemuDir $QemuDir
$qemu = Join-Path $QemuDir 'qemu-system-x86_64.exe'
$qemuImg = Join-Path $QemuDir 'qemu-img.exe'
$uefiCode = Join-Path $QemuDir 'share\edk2-x86_64-code.fd'
$uefiVarsTemplate = Join-Path $QemuDir 'share\edk2-i386-vars.fd'

$imagesDir = Join-Path $KaribakoHome 'images'
$null = [IO.Directory]::CreateDirectory($imagesDir)
$finalDisk = Join-Path $imagesDir $OutputName
if (Test-Path -LiteralPath $finalDisk) {
    throw "Base image already exists at $finalDisk. Keep it for existing sandboxes and choose a new -OutputName."
}

$stage = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ('karibako-winbase-' + [guid]::NewGuid().ToString('N')))
try {
    $disk = Join-Path $stage.FullName 'base.qcow2'
    $vars = Join-Path $stage.FullName 'efivars.fd'
    $oemDir = New-Item -ItemType Directory -Path (Join-Path $stage.FullName 'oem')

    & $qemuImg create -f qcow2 $disk "${DiskGiB}G"
    if ($LASTEXITCODE -ne 0) { throw "qemu-img create failed ($LASTEXITCODE)" }
    Copy-Item -LiteralPath $uefiVarsTemplate -Destination $vars

    # Startup helper installed into the Windows base image. On each VM boot, it
    # checks for the CIDATA seed volume and runs user-data.ps1 as SYSTEM.
    $seedRunner = @'
$ErrorActionPreference = 'Stop'
foreach ($drive in [IO.DriveInfo]::GetDrives()) {
    try {
        if ($drive.IsReady -and $drive.VolumeLabel -eq 'CIDATA') {
            $root = $drive.RootDirectory.FullName.TrimEnd('\')
            foreach ($name in 'user-data.ps1', 'USER-DATA.PS1', 'user-data', 'USER-DATA') {
                $script = Join-Path $root $name
                if (Test-Path -LiteralPath $script -PathType Leaf) {
                    & powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $script
                    exit $LASTEXITCODE
                }
            }
        }
    } catch {}
}
'@
    [IO.File]::WriteAllText((Join-Path $oemDir.FullName 'run-seed.ps1'), $seedRunner, [Text.UTF8Encoding]::new($false))

    # Post-install script run by the base-image builder to register the startup
    # seed task and verify OpenSSH Server + Git for Windows are present.
    $installScript = @'
$ErrorActionPreference = 'Stop'
$kbDir = Join-Path $env:ProgramData 'Karibako'
$null = New-Item -ItemType Directory -Force -Path $kbDir
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'run-seed.ps1') -Destination (Join-Path $kbDir 'run-seed.ps1') -Force
& icacls.exe $kbDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null

# Ensure OpenSSH Server capability is installed (offline when included on media, or online during prep).
$sshCap = Get-WindowsCapability -Online -Name 'OpenSSH.Server*' | Select-Object -First 1
if ($sshCap -and $sshCap.State -ne 'Installed') {
    Add-WindowsCapability -Online -Name $sshCap.Name | Out-Null
}
Set-Service -Name 'sshd' -StartupType Automatic

# Register a LocalSystem startup task to apply Karibako's CIDATA seed ISO on boot.
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "C:\ProgramData\Karibako\run-seed.ps1"'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId 'NT AUTHORITY\SYSTEM' -LogonType ServiceAccount -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
Register-ScheduledTask -TaskName 'KaribakoSeed' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null

Write-Host 'Installed KaribakoSeed startup task. Install Git for Windows (if not yet installed) and shut down the VM.'
'@
    [IO.File]::WriteAllText((Join-Path $oemDir.FullName 'install-karibako-guest.ps1'), $installScript, [Text.UTF8Encoding]::new($false))

    Write-Host "Starting Windows base-image setup VM (QEMU + WHPX + UEFI)..."
    Write-Host "1. Complete Windows Setup (load viostor and vioserial drivers from the VirtIO CD-ROM)."
    Write-Host "2. Inside Windows (as Administrator), install OpenSSH Server and Git for Windows, then run:"
    Write-Host "     E:\install-karibako-guest.ps1   (from the QEMU vvfat drive containing install-karibako-guest.ps1)"
    Write-Host "3. Shut down Windows cleanly so QEMU exits and this script hashes and saves $finalDisk."

    $displayArgs = if ($Display) { @() } else { @('-display', 'sdl') }
    $qemuArgs = @(
        '-name', 'karibako-prepare-windows',
        '-machine', 'q35',
        '-accel', 'whpx',
        '-smp', "$CPUs",
        '-m', "$MemoryMiB",
        '-rtc', 'base=localtime,driftfix=slew',
        '-drive', "if=pflash,format=raw,readonly=on,file=$($uefiCode.Replace(',', ',,'))",
        '-drive', "if=pflash,format=raw,file=$($vars.Replace(',', ',,'))",
        '-drive', "file=$($disk.Replace(',', ',,')),format=qcow2,if=virtio",
        '-drive', "file=$($WindowsISO.Replace(',', ',,')),media=cdrom,readonly=on",
        '-drive', "file=$($VirtioISO.Replace(',', ',,')),media=cdrom,readonly=on",
        '-drive', "file=fat:ro:$($oemDir.FullName.Replace(',', ',,')),format=raw,if=virtio",
        '-device', 'virtio-serial-pci',
        '-device', 'qemu-xhci',
        '-device', 'usb-tablet'
    ) + $displayArgs

    & $qemu @qemuArgs
    if ($LASTEXITCODE -ne 0) { throw "QEMU exited with code $LASTEXITCODE" }

    Write-Host "Moving prepared base image to $finalDisk..."
    Move-Item -LiteralPath $disk -Destination $finalDisk
    Write-Host "Computing SHA-256 (this may take a few seconds for large images)..."
    $hash = (Get-FileHash -LiteralPath $finalDisk -Algorithm SHA256).Hash.ToLowerInvariant()

    Write-Host ""
    Write-Host "Windows base image ready: $finalDisk"
    Write-Host "Add this section to karibako.toml:"
    Write-Host ""
    Write-Host "[guest]"
    Write-Host 'os = "windows"'
    Write-Host "image = `"$OutputName`""
    Write-Host "sha256 = `"$hash`""
    Write-Host 'firmware = "uefi"'
} finally {
    if (Test-Path -LiteralPath $stage.FullName) {
        Remove-Item -LiteralPath $stage.FullName -Recurse -Force
    }
}
