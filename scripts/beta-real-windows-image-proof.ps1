$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$PSNativeCommandUseErrorActionPreference = $false

function Run-Command($Command, [string[]]$Arguments) {
    & $Command @Arguments
    if ($LASTEXITCODE) { throw "$Command exited $LASTEXITCODE" }
}
function Download ($URL, $Path) {
    Run-Command curl.exe @('--fail', '--location', '--retry', '2', '--silent', '--show-error', '--output', $Path, $URL)
}

$work = Join-Path $env:RUNNER_TEMP 'kb-real-windows'
$null = New-Item -ItemType Directory -Path $work
Get-PSDrive -PSProvider FileSystem | Format-Table Name,Used,Free,Root
$installer = Join-Path $work 'qemu-pinned.exe'
# Pin is verified by the repo installer below, independently of the expired publisher TLS certificate.
Run-Command curl.exe @('--insecure', '--fail', '--location', '--retry', '2', '--silent', '--show-error', '--output', $installer, 'https://qemu.weilnetz.de/w64/2026/qemu-w64-setup-20260811.exe')
$env:KARIBAKO_QEMU_DIR = & .\scripts\install-qemu.ps1 -InstallRoot (Join-Path $work 'qemu') -Installer $installer
Remove-Item $installer
$qemu = Join-Path $env:KARIBAKO_QEMU_DIR 'qemu-system-x86_64.exe'
$imageTool = Join-Path $env:KARIBAKO_QEMU_DIR 'qemu-img.exe'
$share = Join-Path $env:KARIBAKO_QEMU_DIR 'share'
$cli = (Resolve-Path .\build\karibako.exe).Path
$env:KARIBAKO_HOME = Join-Path $work 'state'
$images = Join-Path $env:KARIBAKO_HOME 'images'
$null = New-Item -ItemType Directory -Path $images -Force
Run-Command $cli @('doctor', '--json')

$archive = Join-Path $work 'mingit.zip'
$vhd = Join-Path $work 'server2025-eval.vhdx'
$drivers = Join-Path $work 'virtio-win.iso'
Write-Host 'Downloading the Microsoft Evaluation Center VHDX, then VirtIO and Git for Windows.'
Download 'https://aka.ms/WinServ2025vhd-enus' $vhd
Download 'https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/stable-virtio/virtio-win.iso' $drivers
Download 'https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.1/MinGit-2.56.1-64-bit.zip' $archive
if ((Get-FileHash $archive -Algorithm SHA256).Hash -ne '4a92850b6e917da4fd010669b614b55dccf5b0ec333a534cc4be4700dfefdafd') {
    throw 'MinGit digest changed.'
}
Run-Command $imageTool @('info', '-f', 'vhdx', $vhd)

Write-Host 'Installing VirtIO drivers and image preparation files into the offline evaluation image.'
$iso = Mount-DiskImage -ImagePath $drivers -PassThru
$attached = Mount-DiskImage -ImagePath $vhd -PassThru
try {
    $driverRoot = '{0}:\' -f ($iso | Get-Volume).DriveLetter
    $disk = $attached | Get-Disk
    Get-Partition -DiskNumber $disk.Number | Format-Table PartitionNumber,DriveLetter,Type,Size
    $guestRoot = Get-Partition -DiskNumber $disk.Number |
        Where-Object { $_.DriveLetter -and (Test-Path ('{0}:\Windows\System32\Config\SYSTEM' -f $_.DriveLetter)) } |
        ForEach-Object { '{0}:\' -f $_.DriveLetter } | Select-Object -First 1
    if (!$guestRoot -or $guestRoot -eq ($env:SystemDrive + '\')) { throw 'Mounted offline Windows system volume was not found.' }
    foreach ($driver in 'viostor','vioserial') {
        $parent = Join-Path $driverRoot $driver
        $driverDir = Join-Path $parent '2k25\amd64'
        if (!(Test-Path $driverDir)) { $driverDir = Join-Path $parent '2k22\amd64' }
        Add-WindowsDriver -Path $guestRoot -Driver $driverDir -Recurse | Out-Host
    }
    # Supply the default UEFI boot path for fresh per-VM firmware variables.
    $efi = Get-Partition -DiskNumber $disk.Number | Where-Object GptType -eq '{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}'
    if ($efi) {
        $mount = Join-Path $work 'guest-efi'
        $null = New-Item -ItemType Directory $mount
        Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $efi.PartitionNumber -AccessPath "$mount\"
        try {
            $fallback = Join-Path $mount 'EFI\Boot\bootx64.efi'
            if (!(Test-Path $fallback)) {
                $null = New-Item -ItemType Directory (Split-Path $fallback) -Force
                Copy-Item (Join-Path $mount 'EFI\Microsoft\Boot\bootmgfw.efi') $fallback
            }
        } finally {
            Remove-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $efi.PartitionNumber -AccessPath "$mount\"
        }
    }
    $prep = Join-Path $guestRoot 'KaribakoPrep'
    $null = New-Item -ItemType Directory $prep
    Run-Command go.exe @('build', '-o', (Join-Path $prep 'prepare.exe'), './scripts/beta-windows-prep-service')
    $script = Get-Content .\scripts\prepare-windows-base.ps1 -Raw
    foreach ($file in @(@('seedRunner', 'run-seed.ps1'), @('installScript', 'install-karibako-guest.ps1'))) {
        $pattern = '(?ms)^\s*\$' + $file[0] + " = @'\r?\n(.+?)\r?\n'@"
        $match = [regex]::Match($script, $pattern)
        if (!$match.Success) { throw "Could not locate preparation script $($file[0])" }
        Set-Content -LiteralPath (Join-Path $prep $file[1]) -Value $match.Groups[1].Value -Encoding UTF8
    }
    Expand-Archive -LiteralPath $archive -DestinationPath (Join-Path $guestRoot 'MinGit')
    @'
$ErrorActionPreference = 'Stop'
try {
    $path = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    [Environment]::SetEnvironmentVariable('Path', $path + ';C:\MinGit\cmd', 'Machine')
    & C:\MinGit\cmd\git.exe --version
    & C:\KaribakoPrep\install-karibako-guest.ps1
    if (!(Get-ScheduledTask -TaskName KaribakoSeed)) { throw 'KaribakoSeed task missing' }
    Set-Service -Name KaribakoBetaPrep -StartupType Disabled
    Write-Host 'KARIBAKO-OFFICIAL-PREPARED'
} catch {
    Write-Host "KARIBAKO-OFFICIAL-FAILED: $_"
}
shutdown.exe /s /f /t 3
'@ | Set-Content -LiteralPath (Join-Path $prep 'prepare.ps1') -Encoding UTF8
    Run-Command reg.exe @('load', 'HKLM\KBWindowsEval', (Join-Path $guestRoot 'Windows\System32\Config\SYSTEM'))
    try {
        $sys = 'HKLM\KBWindowsEval\ControlSet001\Services\KaribakoBetaPrep'
        Run-Command reg.exe @('add', $sys, '/v', 'ImagePath', '/t', 'REG_EXPAND_SZ', '/d', 'C:\KaribakoPrep\prepare.exe', '/f')
        foreach ($property in @(@('Start','2'), @('Type','16'), @('ErrorControl','1'))) {
            Run-Command reg.exe @('add', $sys, '/v', $property[0], '/t', 'REG_DWORD', '/d', $property[1], '/f')
        }
        Run-Command reg.exe @('add', $sys, '/v', 'ObjectName', '/t', 'REG_SZ', '/d', 'LocalSystem', '/f')
    } finally {
        Run-Command reg.exe @('unload', 'HKLM\KBWindowsEval')
    }
} finally {
    Dismount-DiskImage -ImagePath $vhd | Out-Null
    Dismount-DiskImage -ImagePath $drivers | Out-Null
}
Remove-Item $drivers, $archive

$base = Join-Path $images 'windows-server-2025-eval.qcow2'
Write-Host 'Converting the prepared VHDX to a standalone qcow2.'
Run-Command $imageTool @('convert', '-p', '-c', '-f', 'vhdx', '-O', 'qcow2', $vhd, $base)
Remove-Item $vhd
$vars = Join-Path $work 'efivars.fd'
Copy-Item (Join-Path $share 'edk2-i386-vars.fd') $vars
$serial = Join-Path $work 'console.log'
$args = @(
    '-machine','q35','-accel','whpx','-m','4096','-smp','4','-display','none',
    '-nic','none','-no-reboot','-rtc','base=localtime,driftfix=slew',
    '-drive',"if=pflash,format=raw,readonly=on,file=`"$(Join-Path $share 'edk2-x86_64-code.fd')`"",
    '-drive',"if=pflash,format=raw,file=`"$vars`"",
    '-drive',"file=`"$base`",format=qcow2,if=virtio",
    '-device','virtio-serial-pci','-serial',"file:`"$serial`""
)
$guest = Start-Process -FilePath $qemu -ArgumentList $args -PassThru -RedirectStandardError (Join-Path $work 'qemu.stderr')
try {
    if (!$guest.WaitForExit(420000)) { throw 'Windows evaluation preparation took longer than seven minutes.' }
} finally {
    if (!$guest.HasExited) { $guest.Kill(); $guest.WaitForExit() }
    if (Test-Path $serial) { Get-Content $serial | Out-Host }
    Get-Content (Join-Path $work 'qemu.stderr') | Out-Host
}
if (!(Select-String -Path $serial -SimpleMatch 'KARIBAKO-OFFICIAL-PREPARED' -Quiet)) { throw 'No preparation success marker.' }
$hash = (Get-FileHash -Algorithm SHA256 $base).Hash.ToLowerInvariant()
Run-Command $imageTool @('info', $base)
$usage = & $cli check windows-image --image (Split-Path -Leaf $base) --image-sha256 $hash --disk 128 --json
$status = $LASTEXITCODE
$usage | Out-Host
if ($status -ne 0) { throw "Prepared Windows CLI qualification failed ($status)" }
if ((Get-FileHash -Algorithm SHA256 $base).Hash.ToLowerInvariant() -ne $hash) { throw 'Image bytes changed during qualification.' }
