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
function Find-GuestRoot($Disk) {
    $volume = Get-Partition -DiskNumber $Disk.Number |
        Where-Object { $_.DriveLetter -and (Test-Path ('{0}:\Windows\System32\Config\SYSTEM' -f $_.DriveLetter)) } |
        ForEach-Object { '{0}:\' -f $_.DriveLetter } | Select-Object -First 1
    if (!$volume -or $volume -eq ($env:SystemDrive + '\')) { throw 'Mounted offline Windows system volume was not found.' }
    $volume
}

$work = Join-Path $env:RUNNER_TEMP 'kb-real-windows'
$null = New-Item -ItemType Directory -Path $work
Get-PSDrive -PSProvider FileSystem | Format-Table Name,Used,Free,Root
if ((Get-Service -Name vmms).Status -ne 'Running' -or !(Get-VMHost)) { throw 'The runner does not have an active Hyper-V management service.' }
$installer = Join-Path $work 'qemu-pinned.exe'
# Supply the verified immutable archive over HTTPS to the standard checksum checker.
Run-Command curl.exe @('--proto', '=https', '--proto-redir', '=https', '--fail', '--location', '--retry', '2', '--silent', '--show-error', '--output', $installer, 'https://web.archive.org/web/20261130024255id_/https://qemu.weilnetz.de/w64/2026/qemu-w64-setup-20260811.exe')
$env:KARIBAKO_QEMU_DIR = & .\scripts\install-qemu.ps1 -InstallRoot (Join-Path $work 'qemu') -Installer $installer
Remove-Item $installer
$imageTool = Join-Path $env:KARIBAKO_QEMU_DIR 'qemu-img.exe'
$cli = (Resolve-Path .\build\karibako.exe).Path
$env:KARIBAKO_HOME = Join-Path $work 'state'
$images = Join-Path $env:KARIBAKO_HOME 'images'
$null = New-Item -ItemType Directory -Path $images -Force
Run-Command $cli @('doctor', '--json')

$archive = Join-Path $work 'mingit.zip'
$sourceVhd = Join-Path $work 'server2025-eval.vhdx'
$vhd = Join-Path $work 'server2025-preparation.vhdx'
$drivers = Join-Path $work 'virtio-win.iso'
Write-Host 'Downloading the Microsoft Evaluation Center VHDX, then VirtIO and Git for Windows.'
Download 'https://aka.ms/WinServ2025vhd-enus' $sourceVhd
Download 'https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/archive-virtio/virtio-win-0.1.302-1/virtio-win-0.1.302.iso' $drivers
if ((Get-FileHash $drivers -Algorithm SHA256).Hash -ne '303f7ae40dad495d6ae474fdc571df58958a4dbc5c37a522d80f9a203867949d') {
    throw 'VirtIO driver ISO digest changed.'
}
Download 'https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.1/MinGit-2.56.1-64-bit.zip' $archive
if ((Get-FileHash $archive -Algorithm SHA256).Hash -ne '4a92850b6e917da4fd010669b614b55dccf5b0ec333a534cc4be4700dfefdafd') {
    throw 'MinGit digest changed.'
}
Run-Command $imageTool @('info', '-f', 'vhdx', $sourceVhd)
$sourceDigest = (Get-FileHash -Algorithm SHA256 -LiteralPath $sourceVhd).Hash
Copy-Item -LiteralPath $sourceVhd -Destination $vhd

Write-Host 'Installing VirtIO drivers and image preparation files into the offline evaluation image.'
$iso = Mount-DiskImage -ImagePath $drivers -PassThru
$attached = Mount-DiskImage -ImagePath $vhd -PassThru
try {
    $driverRoot = '{0}:\' -f ($iso | Get-Volume).DriveLetter
    $disk = $attached | Get-Disk
    Get-Partition -DiskNumber $disk.Number | Format-Table PartitionNumber,DriveLetter,Type,Size
    $guestRoot = Find-GuestRoot $disk
    foreach ($driver in 'viostor','vioserial') {
        $parent = Join-Path $driverRoot $driver
        $driverDir = Join-Path $parent '2k25\amd64'
        if (!(Test-Path $driverDir)) { $driverDir = Join-Path $parent '2k22\amd64' }
        Add-WindowsDriver -Path $guestRoot -Driver $driverDir -Recurse | Out-Host
    }
    # The official evaluation VHD is generalized and starts in OOBE.
    $password = 'Kb9!' + [guid]::NewGuid().ToString('N')
    $answer = @"
<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-International-Core" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <InputLocale>en-US</InputLocale>
      <SystemLocale>en-US</SystemLocale>
      <UILanguage>en-US</UILanguage>
      <UserLocale>en-US</UserLocale>
    </component>
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <OOBE>
        <HideEULAPage>true</HideEULAPage>
        <HideLocalAccountScreen>true</HideLocalAccountScreen>
        <HideOnlineAccountScreens>true</HideOnlineAccountScreens>
        <HideWirelessSetupInOOBE>true</HideWirelessSetupInOOBE>
        <ProtectYourPC>3</ProtectYourPC>
      </OOBE>
      <UserAccounts>
        <AdministratorPassword><Value>$password</Value><PlainText>true</PlainText></AdministratorPassword>
      </UserAccounts>
    </component>
  </settings>
</unattend>
"@
    $panther = Join-Path $guestRoot 'Windows\Panther'
    $null = New-Item -ItemType Directory $panther -Force
    Set-Content -LiteralPath (Join-Path $panther 'unattend.xml') -Value $answer -Encoding UTF8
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
    for ($attempt = 0; $attempt -lt 60; $attempt++) {
        $setup = Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\Setup'
        if (!$setup.SystemSetupInProgress -and !$setup.OOBEInProgress) { break }
        Start-Sleep -Seconds 2
    }
    if ($setup.SystemSetupInProgress -or $setup.OOBEInProgress) { throw 'Windows OOBE did not finish' }
    $path = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    [Environment]::SetEnvironmentVariable('Path', $path + ';C:\MinGit\cmd', 'Machine')
    & C:\MinGit\cmd\git.exe --version
    & C:\KaribakoPrep\install-karibako-guest.ps1
    if (!(Get-ScheduledTask -TaskName KaribakoSeed)) { throw 'KaribakoSeed task missing' }
    Set-Service -Name KaribakoBetaPrep -StartupType Disabled
    Remove-Item -LiteralPath C:\Windows\Panther\unattend.xml -ErrorAction SilentlyContinue
    Set-Content -LiteralPath C:\KaribakoPrep\result.txt -Value 'KARIBAKO-OFFICIAL-PREPARED' -Encoding ASCII
} catch {
    Set-Content -LiteralPath C:\KaribakoPrep\result.txt -Value "KARIBAKO-OFFICIAL-FAILED: $_" -Encoding ASCII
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
        Run-Command reg.exe @('add', $sys, '/v', 'DependOnService', '/t', 'REG_MULTI_SZ', '/d', 'Schedule', '/f')
    } finally {
        Run-Command reg.exe @('unload', 'HKLM\KBWindowsEval')
    }
} finally {
    Dismount-DiskImage -ImagePath $vhd | Out-Null
    Dismount-DiskImage -ImagePath $drivers | Out-Null
}
Remove-Item $drivers, $archive

Write-Host 'Finishing Windows evaluation setup in an isolated Generation 2 Hyper-V VM.'
$vmName = 'kb-prep-' + [guid]::NewGuid().ToString('N')
$vm = New-VM -Name $vmName -Generation 2 -MemoryStartupBytes 4GB -BootDevice VHD -VHDPath $vhd -Path $work
try {
    Set-VM -VM $vm -ProcessorCount 4 -AutomaticCheckpointsEnabled $false -CheckpointType Disabled
    Get-VMNetworkAdapter -VM $vm | Remove-VMNetworkAdapter
    if (Get-VMNetworkAdapter -VM $vm) { throw 'The preparation VM must have no network adapter.' }
    Start-VM -VM $vm
    $deadline = [DateTime]::UtcNow.AddMinutes(15)
    do {
        $state = (Get-VM -Id $vm.Id).State
        if ($state -eq 'Off') { break }
        Start-Sleep -Seconds 3
    } while ([DateTime]::UtcNow -lt $deadline)
    if ($state -ne 'Off') { throw "The preparation VM did not shut down after fifteen minutes (state $state)." }
} finally {
    try {
        if ((Get-VM -Id $vm.Id).State -ne 'Off') { Stop-VM -VM $vm -TurnOff -Force }
    } finally {
        Remove-VM -VM $vm -Force
    }
}

$prepared = Mount-DiskImage -ImagePath $vhd -Access ReadOnly -PassThru
try {
    $guestRoot = Find-GuestRoot ($prepared | Get-Disk)
    $result = Join-Path $guestRoot 'KaribakoPrep\result.txt'
    if (!(Test-Path -LiteralPath $result)) { throw 'The Hyper-V preparation VM shut down without a result marker.' }
    $marker = (Get-Content -LiteralPath $result -Raw).Trim()
    Write-Host $marker
    if ($marker -ne 'KARIBAKO-OFFICIAL-PREPARED') { throw 'Windows guest preparation did not succeed.' }
} finally {
    Dismount-DiskImage -ImagePath $vhd | Out-Null
}
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $sourceVhd).Hash -ne $sourceDigest) { throw 'The downloaded evaluation image changed during preparation.' }
$base = Join-Path $images 'windows-server-2025-eval.qcow2'
Write-Host 'Converting the prepared VHDX to a standalone qcow2 before launching pinned WHPX.'
Run-Command $imageTool @('convert', '-m', '8', '-f', 'vhdx', '-O', 'qcow2', $vhd, $base)
Run-Command $imageTool @('check', '-q', '-f', 'qcow2', $base)
$hash = (Get-FileHash -Algorithm SHA256 $base).Hash.ToLowerInvariant()
Run-Command $imageTool @('info', $base)

$baseline = (Resolve-Path .\build\karibako-baseline.exe).Path
$probeArgs = @('check','windows-image','--image',(Split-Path -Leaf $base),'--image-sha256',$hash,'--disk','64','--json')

function Run-Comparison($Label, $Program) {
    $logPath = Join-Path $work $Label
    $null = New-Item -ItemType Directory -Path $logPath
    $watcher = Start-Job -ArgumentList $env:KARIBAKO_HOME, $logPath -ScriptBlock {
        param($homeDir, $destination)
        while ($true) {
            $dir = Get-ChildItem -LiteralPath (Join-Path $homeDir 'instances') -Directory -Filter 'windows-check-*' -ErrorAction SilentlyContinue | Select-Object -First 1
            if ($dir) {
                foreach ($name in 'console.log', 'supervisor.log') {
                    Copy-Item -LiteralPath (Join-Path $dir.FullName $name) -Destination $destination -Force -ErrorAction SilentlyContinue
                }
            }
            Start-Sleep -Milliseconds 600
        }
    }
    try {
        $stdout = Join-Path $logPath 'check.stdout'
        $stderr = Join-Path $logPath 'check.stderr'
        $process = Start-Process -FilePath $Program -ArgumentList $probeArgs -Wait -PassThru -RedirectStandardOutput $stdout -RedirectStandardError $stderr
        Write-Host "$Label check exit code $($process.ExitCode)"
        foreach ($name in 'check.stdout', 'check.stderr', 'console.log', 'supervisor.log') {
            $path = Join-Path $logPath $name
            if (Test-Path -LiteralPath $path) { Get-Content -LiteralPath $path | Out-Host }
        }
        $process.ExitCode
    } finally {
        Stop-Job $watcher -ErrorAction SilentlyContinue
        Remove-Job $watcher -Force -ErrorAction SilentlyContinue
    }
}

$null = Run-Comparison 'baseline-default' $baseline
$status = Run-Comparison 'documented-cpu-hypervisor-interrupts' $cli
if ($status -ne 0) {
    $env:KARIBAKO_TEST_WHPX_USER_IRQ = '1'
    $status = Run-Comparison 'documented-cpu-qemu-interrupts' $cli
}
if ($status -ne 0) { throw "Prepared Windows qualification failed ($status)" }
if ((Get-FileHash -Algorithm SHA256 $base).Hash.ToLowerInvariant() -ne $hash) { throw 'Image bytes changed during qualification.' }
Write-Host 'Creating a normal sandbox and exercising Git 2.56.1 as the provisioned agent.'
$baseName = Split-Path -Leaf $base
Run-Command $cli @('create','win-owner','--guest','windows','--image',$baseName,'--image-sha256',$hash,'--disk','64')
$ownerProbe = '[Security.Principal.WindowsIdentity]::GetCurrent().User.Value; (Get-Acl ''C:\workspace'').GetOwner([Security.Principal.SecurityIdentifier]).Value'
$owners = @(Run-Command $cli @('exec','win-owner','--','powershell.exe','-NoProfile','-Command',$ownerProbe))
if ($owners.Count -ne 2 -or $owners[0].Trim() -ne $owners[1].Trim()) { throw "Workspace ownership differs from the actual agent: $owners" }
$dirty = @(Run-Command $cli @('exec','win-owner','--','git','status','--porcelain'))
if ($dirty.Count) { throw "New checkout is not clean: $dirty" }
$exception = & $cli exec win-owner -- git config --get-all safe.directory
if ($LASTEXITCODE -ne 1 -or $exception) { throw 'Unexpected Git safe.directory exception in the native qualification.' }
Write-Host 'KARIBAKO-NATIVE-WORKSPACE-OWNERSHIP-PASSED'

$setArtifact = 'Set-Content -LiteralPath C:\artifacts\proof.txt -Value windows-checkpoint'
Run-Command $cli @('exec','win-owner','--','powershell.exe','-NoProfile','-Command',$setArtifact)
$source = (Run-Command $cli @('inspect','win-owner') | Out-String) | ConvertFrom-Json
Run-Command $cli @('stop','win-owner')
Run-Command $cli @('checkpoint','win-owner','actual-windows')
$restored = (Run-Command $cli @('restore','actual-windows','win-restored') | Out-String) | ConvertFrom-Json
if (!$restored.id -or $source.id -eq $restored.id) { throw 'Restore keeps the old instance identity.' }
foreach ($file in 'identity', 'known_hosts') {
    $old = Get-FileHash (Join-Path $env:KARIBAKO_HOME "instances\win-owner\$file")
    $new = Get-FileHash (Join-Path $env:KARIBAKO_HOME "instances\win-restored\$file")
    if ($old.Hash -eq $new.Hash) { throw "Restore reused $file" }
}
Run-Command $cli @('start','win-restored')
$artifact = Run-Command $cli @('exec','win-restored','--','powershell.exe','-NoProfile','-Command','Get-Content -LiteralPath C:\artifacts\proof.txt')
if ($artifact.Trim() -ne 'windows-checkpoint') { throw 'Restored guest could not read its artifact.' }
Run-Command $cli @('stop','win-restored')
Run-Command $cli @('start','win-owner')
$artifact = Run-Command $cli @('exec','win-owner','--','powershell.exe','-NoProfile','-Command','Get-Content -LiteralPath C:\artifacts\proof.txt')
if ($artifact.Trim() -ne 'windows-checkpoint') { throw 'Original guest could not read its artifact.' }
Run-Command $cli @('stop','win-owner')
if ((Get-FileHash -Algorithm SHA256 $base).Hash.ToLowerInvariant() -ne $hash) { throw 'Base digest changed during the native restore proof.' }
Write-Host 'KARIBAKO-NATIVE-WINDOWS-RESTORE-PASSED'
