# Install the pinned Windows x64 release from GitHub or a local pair of assets.
[CmdletBinding()]
param([string]$AssetDirectory, [switch]$Check)

function Get-KaribakoPath([string]$Path, [string]$Root, [string]$Bin) {
    $owned = '^' + [regex]::Escape($Root.TrimEnd('\')) + '\\windows-amd64-[a-f0-9]{16}$'
    $entries = @($Bin)
    if ($Path) {
        foreach ($entry in $Path.Split(';')) {
            $expanded = [Environment]::ExpandEnvironmentVariables($entry.Trim().Trim('"')).TrimEnd('\')
            if ($expanded -notmatch $owned) { $entries += $entry }
        }
    }
    $entries -join ';'
}

function Set-KaribakoUserEnvironment([string]$Root, [string]$Bin, [string]$Qemu, [string[]]$ToolDirs) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
        $raw = $key.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $newPath = Get-KaribakoPath $raw $Root $Bin
        $machine = [Environment]::GetEnvironmentVariable('Path', 'Machine')
        foreach ($dir in $ToolDirs) {
            if (([Environment]::ExpandEnvironmentVariables("$machine;$newPath") -split ';') -notcontains $dir) {
                $newPath += ";$dir"
            }
        }
        if ($newPath -cne $raw) {
            $kind = if ($null -ne $raw) { $key.GetValueKind('Path') } else { 'ExpandString' }
            $key.SetValue('Path', $newPath, $kind)
        }
        # The User setter also broadcasts the changes to Explorer for new terminals.
        try { [Environment]::SetEnvironmentVariable('KARIBAKO_QEMU_DIR', $Qemu, 'User') }
        catch {
            if ($newPath -cne $raw) {
                if ($null -eq $raw) { $key.DeleteValue('Path') } else { $key.SetValue('Path', $raw, $kind) }
            }
            throw
        }
    } finally { $key.Dispose() }
}

function Find-Application([string]$Name, [string[]]$Locations) {
    $app = Get-Command $Name -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($app) { return $app.Source }
    foreach ($location in $Locations) {
        if (Test-Path -LiteralPath $location -PathType Leaf) { return $location }
    }
}

function Install-WinGetTool([string]$Name, [string]$Id, [string[]]$Locations) {
    $app = Find-Application $Name $Locations
    if (!$app) {
        $winget = Find-Application 'winget.exe'
        if (!$winget) { throw "Install Microsoft's App Installer for WinGet, then rerun setup to install $Id." }
        Write-Host "Installing $Id with WinGet"
        & $winget install --id $Id --exact --source winget --accept-source-agreements --accept-package-agreements | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "WinGet could not install $Id (exit $LASTEXITCODE)." }
        $app = Find-Application $Name $Locations
        if (!$app) { throw "$Name could not be found after installing $Id. Reopen PowerShell and rerun setup." }
    }
    $app
}

function Install-WindowsComponent([string]$Name, [string[]]$Options) {
    Write-Host "Enabling $Name. Windows may request administrator approval."
    $dism = Join-Path ([Environment]::SystemDirectory) 'dism.exe'
    $process = Start-Process -FilePath $dism -ArgumentList (@('/Online', '/NoRestart') + $Options) -Verb RunAs -WindowStyle Hidden -Wait -PassThru
    if ($process.ExitCode -eq 3010) { throw "Restart Windows, then rerun this installer to finish enabling $Name." }
    if ($process.ExitCode -ne 0) { throw "Windows could not enable $Name (DISM exit $($process.ExitCode)). See %WINDIR%\Logs\DISM\dism.log." }
}

function Invoke-KaribakoCompatibility([string]$Cli, [string]$ActiveVersion, [string]$Tag, [string]$ArchiveHash, [switch]$Check) {
    $candidateVersion = & $Cli version
    if ($LASTEXITCODE -ne 0 -or $candidateVersion -cne $Tag) { throw "Expected Karibako $Tag, got '$candidateVersion'." }

    # An immutable preview bundle shipped before upgrade-check existed.
    if ($ArchiveHash -eq '5252f25f5cfd8bf48489ab61831e1f9b835c561a06afd2ff6c06c3b431b74bd1') {
        if ($Check -or ($ActiveVersion -and $ActiveVersion -cne $candidateVersion)) {
            $homePath = if ($env:KARIBAKO_HOME) { [IO.Path]::GetFullPath($env:KARIBAKO_HOME) } else { Join-Path $env:LOCALAPPDATA 'Karibako' }
            Write-Host "Active version: $ActiveVersion"
            Write-Host "Candidate version: $candidateVersion"
            Write-Host "Data home: $homePath"
            throw 'This published preview predates upgrade compatibility inspection.'
        }
        return
    }
    $report = & $Cli upgrade-check "--active-version=$ActiveVersion"
    $status = $LASTEXITCODE
    $report | Out-Host
    if ($status -ne 0) { throw 'Candidate rejected this data home. Review the compatibility report.' }
}

function Write-KaribakoInstallHistory([string]$History, [string]$Verification, [string]$Activation) {
    if (!$History) { return }
    try {
        $status = Join-Path $History 'status'
        $pending = Join-Path $History '.status'
        [IO.File]::WriteAllText($pending, "verification=$Verification`nactivation=$Activation`n")
        if ([IO.File]::Exists($status)) {
            # Windows PowerShell binds a plain null string as an empty backup path.
            [IO.File]::Replace($pending, $status, [NullString]::Value)
        }
        else { [IO.File]::Move($pending, $status) }
    } catch { Write-Warning 'Could not update Karibako installer history.' }
}

function New-KaribakoInstallHistory([string]$Root, [string]$Tag, [string]$Previous) {
    $history = Join-Path (Join-Path $Root 'install-history') ('attempt.' + [guid]::NewGuid().ToString('N'))
    $dataHome = if ($env:KARIBAKO_HOME) { [IO.Path]::GetFullPath($env:KARIBAKO_HOME) }
        else { Join-Path $env:LOCALAPPDATA 'Karibako' }
    New-Item -ItemType Directory -Path $history -Force | Out-Null
    [IO.File]::WriteAllText((Join-Path $history 'candidate-version'), "$Tag`n")
    [IO.File]::WriteAllText((Join-Path $history 'previous-version'), "$Previous`n")
    [IO.File]::WriteAllText((Join-Path $history 'data-home'), "$dataHome`n")
    [IO.File]::WriteAllText((Join-Path $history 'started-at'), ([DateTime]::UtcNow.ToString('o') + "`n"))
    Write-KaribakoInstallHistory $history 'in_progress' 'in_progress'
    $history
}

function Install-Karibako([string]$AssetDirectory, [switch]$Check) {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $PSNativeCommandUseErrorActionPreference = $false
    if ($env:OS -ne 'Windows_NT' -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $env:PROCESSOR_ARCHITEW6432) {
        throw 'Run this installer in x64 PowerShell on Windows 11 x64.'
    }
    $tag = 'v0.1-alpha'
    $base = "https://github.com/junzhengca/karibako/releases/download/$tag"
    $name = 'karibako-windows-amd64.zip'
    $tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
    $stage = New-Item -ItemType Directory -Path (Join-Path $tempRoot ('karibako-release-' + [guid]::NewGuid()))
    $oldQemu = $env:KARIBAKO_QEMU_DIR
    $oldPath = $env:Path
    $activated = $false
    $verified = $false
    $history = $null
    $root = Join-Path $env:LOCALAPPDATA 'Programs\Karibako'
    try {
        $activeVersion = ''
        $activeCli = Find-Application 'karibako.exe'
        if ($activeCli) {
            $activeVersion = & $activeCli version
            if ($LASTEXITCODE -ne 0) { $activeVersion = 'unknown' }
        }
        if (!$Check) {
            try { $history = New-KaribakoInstallHistory $root $tag $activeVersion }
            catch { Write-Warning 'Could not start Karibako installer history.' }
        }
        foreach ($file in $name, "$name.sha256") {
            $dest = Join-Path $stage.FullName $file
            if ($AssetDirectory) {
                Copy-Item -LiteralPath (Join-Path $AssetDirectory $file) -Destination $dest
            } else {
                Invoke-WebRequest -UseBasicParsing -TimeoutSec 300 -Uri "$base/$file" -OutFile $dest
            }
        }
        $archive = Join-Path $stage.FullName $name
        $hash = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
        $sidecar = (Get-Content -Raw -LiteralPath "$archive.sha256").TrimEnd([char[]]"`r`n")
        if ($sidecar -ne "$hash  $name") { throw "Release SHA-256 mismatch for $name." }
        $bundle = Join-Path $stage.FullName 'bundle'
        Expand-Archive -LiteralPath $archive -DestinationPath $bundle
        if ($Check) {
            if (!$env:KARIBAKO_QEMU_DIR) {
                $existingQemu = Find-Application 'qemu-img.exe' (Join-Path $env:ProgramFiles 'qemu\qemu-img.exe')
                if ($existingQemu) { $env:KARIBAKO_QEMU_DIR = Split-Path -Parent $existingQemu }
            }
            Invoke-KaribakoCompatibility -Cli (Join-Path $bundle 'karibako.exe') -ActiveVersion $activeVersion -Tag $tag -ArchiveHash $hash -Check
            return
        }

        $cli = & (Join-Path $bundle 'install.ps1') -InstallRoot $root
        $git = Install-WinGetTool 'git.exe' 'Git.Git' @((Join-Path $env:ProgramFiles 'Git\cmd\git.exe'), (Join-Path $env:LOCALAPPDATA 'Programs\Git\cmd\git.exe'))
        $sshLocation = Join-Path ([Environment]::SystemDirectory) 'OpenSSH\ssh.exe'
        $ssh = Find-Application 'ssh.exe' $sshLocation
        if (!$ssh) {
            Install-WindowsComponent 'OpenSSH Client' @('/Add-Capability', '/CapabilityName:OpenSSH.Client~~~~0.0.1.0')
            $ssh = Find-Application 'ssh.exe' $sshLocation
            if (!$ssh) { throw 'OpenSSH Client is unavailable after setup. Restart Windows and rerun this installer.' }
        }
        $toolDirs = @((Split-Path -Parent $git), (Split-Path -Parent $ssh)) | Select-Object -Unique
        foreach ($dir in $toolDirs) {
            if (($env:Path -split ';') -notcontains $dir) { $env:Path += ";$dir" }
        }

        $systemQemu = Find-Application 'qemu-system-x86_64.exe' (Join-Path $env:ProgramFiles 'qemu\qemu-system-x86_64.exe')
        $candidates = @($env:KARIBAKO_QEMU_DIR)
        if ($systemQemu) { $candidates += Split-Path -Parent $systemQemu }
        $qemuRoot = Join-Path $env:LOCALAPPDATA 'Programs\Karibako-QEMU'
        if (Test-Path -LiteralPath $qemuRoot -PathType Container) {
            $candidates += @(Get-ChildItem -LiteralPath $qemuRoot -Directory | Where-Object {
                $_.Name -match '^\d+\.\d+\.\d+-\d{8}$' -and (Test-Path -LiteralPath (Join-Path $_.FullName 'share\bios-256k.bin') -PathType Leaf)
            } | Sort-Object LastWriteTimeUtc -Descending | ForEach-Object FullName)
        }
        $qemu = $null
        foreach ($dir in $candidates) {
            if ($dir -and (Test-Path -LiteralPath (Join-Path $dir 'qemu-system-x86_64.exe') -PathType Leaf) -and
                (Test-Path -LiteralPath (Join-Path $dir 'qemu-img.exe') -PathType Leaf)) {
                $qemu = (Get-Item -LiteralPath $dir).FullName
                break
            }
        }
        if (!$qemu) {
            $sevenZip = Install-WinGetTool '7z.exe' '7zip.7zip' (Join-Path $env:ProgramFiles '7-Zip\7z.exe')
            $qemu = & (Join-Path $bundle 'install-qemu.ps1') -SevenZip $sevenZip
        }
        $env:KARIBAKO_QEMU_DIR = $qemu
        Invoke-KaribakoCompatibility -Cli $cli -ActiveVersion $activeVersion -Tag $tag -ArchiveHash $hash
        $diagnostic = & $cli doctor --json | Out-String | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0) {
            if (!($diagnostic.problems -like 'WHPX partition unavailable:*')) { throw "Karibako doctor failed: $($diagnostic.problems -join '; ')" }
            $feature = Get-CimInstance Win32_OptionalFeature -Filter "Name = 'HypervisorPlatform'"
            if ($feature.InstallState -eq 1) { throw "Check firmware virtualization and restart Windows. $($diagnostic.problems -join '; ')" }
            Install-WindowsComponent 'Windows Hypervisor Platform' @('/Enable-Feature', '/FeatureName:HypervisorPlatform', '/All')
        }
        & $cli image pull | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "Karibako image pull failed (exit $LASTEXITCODE)." }
        & $cli doctor --boot-test | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "Karibako doctor --boot-test failed (exit $LASTEXITCODE)." }
        $verified = $true
        Write-KaribakoInstallHistory $history 'passed' 'in_progress'
        $bin = Split-Path -Parent $cli
        Set-KaribakoUserEnvironment $root $bin $qemu $toolDirs
        $env:Path = Get-KaribakoPath $env:Path $root $bin
        $activated = $true
        Write-Host "Karibako $tag is ready. Run karibako doctor to check this installation."
    } finally {
        $verification = if ($verified) { 'passed' } else { 'failed' }
        $activation = if ($activated) { 'activated' } else { 'failed' }
        Write-KaribakoInstallHistory $history $verification $activation
        if (!$activated) {
            $env:KARIBAKO_QEMU_DIR = $oldQemu
            $env:Path = $oldPath
        }
        if ($stage.Parent.FullName -eq $tempRoot -and $stage.Name -match '^karibako-release-[a-f0-9-]{36}$' -and
            !(($stage.Attributes) -band [IO.FileAttributes]::ReparsePoint)) {
            Remove-Item -LiteralPath $stage.FullName -Recurse -Force
        }
    }
}

if ($MyInvocation.InvocationName -ne '.') { Install-Karibako -AssetDirectory $AssetDirectory -Check:$Check }
