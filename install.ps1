# Install the pinned Windows x64 release from GitHub or a local pair of assets.
[CmdletBinding()]
param([string]$AssetDirectory, [switch]$Check, [string]$SelectVersion)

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

function Send-KaribakoEnvironmentChange {
    # Registry writes preserve the original PATH type. Notify Explorer about the update.
    if (!('Karibako.EnvironmentNotification' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
namespace Karibako {
    public static class EnvironmentNotification {
        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        public static extern IntPtr SendMessageTimeout(IntPtr hwnd, uint message, IntPtr wParam,
            string lParam, uint flags, uint timeout, out IntPtr result);
    }
}
'@
    }
    $ignored = [IntPtr]::Zero
    [void][Karibako.EnvironmentNotification]::SendMessageTimeout([IntPtr]0xffff, 0x1a, [IntPtr]::Zero,
        'Environment', 2, 1000, [ref]$ignored)
}

function Set-KaribakoUserEnvironment([string]$Root, [string]$Bin, [string]$Qemu, [string[]]$ToolDirs, [switch]$PathOnly) {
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
        if ($PathOnly) {
            if ($newPath -cne $raw) {
                try { Send-KaribakoEnvironmentChange }
                catch { Write-Verbose 'PATH was selected. Sign out and back in if Explorer has not picked up the change.' }
            }
            return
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

# Returns -1, 0 or 1 by SemVer precedence, or $null unless both are release tags.
# Pre-1.0 tags such as v0.2-beta omit the patch number, which counts as 0.
function Compare-KaribakoVersion([string]$Left, [string]$Right) {
    $pattern = '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:\.(0|[1-9][0-9]*))?(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$'
    $a = [regex]::Match($Left, $pattern)
    $b = [regex]::Match($Right, $pattern)
    if (!$a.Success -or !$b.Success) { return $null }
    foreach ($i in 1..3) {
        $order = ([decimal]('0' + $a.Groups[$i].Value)).CompareTo([decimal]('0' + $b.Groups[$i].Value))
        if ($order) { return $order }
    }
    $p = $a.Groups[4].Value
    $q = $b.Groups[4].Value
    if (!$p -or !$q) { return ([int][bool]!$p).CompareTo([int][bool]!$q) }
    $p = $p.Split('.')
    $q = $q.Split('.')
    for ($i = 0; $i -lt [Math]::Min($p.Count, $q.Count); $i++) {
        $pn = $p[$i] -match '^[0-9]+$'
        $qn = $q[$i] -match '^[0-9]+$'
        if ($pn -and $qn) { $order = ([decimal]$p[$i]).CompareTo([decimal]$q[$i]) }
        elseif ($pn -or $qn) { $order = ([int]$qn).CompareTo([int]$pn) }
        else { $order = [Math]::Sign([string]::CompareOrdinal($p[$i], $q[$i])) }
        if ($order) { return $order }
    }
    return $p.Count.CompareTo($q.Count)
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

function Test-KaribakoSignature([string]$Stage, [string]$Archive, [string]$Hash, [string]$Tag, [string]$AssetDirectory) {
    # The v0.2-beta archive predates release signing, so it is pinned by digest instead.
    if ($Hash -in @('83e137e9ac73ccfad8ac4092b80dd749031525c68cc4a7a3c1ca3397c1113032', $env:KARIBAKO_UNSIGNED_ARCHIVE_SHA256)) { return }
    # Release signatures are verified with this GitHub CLI and Sigstore trusted root (docs/releases.md#release-signatures).
    $gh = 'gh_2.106.1_windows_amd64.zip'
    $pins = @{ $gh = '13a7ffb0aee8d0a172a6749916dd6d7b6b5013d4c3b08ef0533c6be769f61425'
        'sigstore-trusted-root.jsonl' = '3c2cc7f357dc064ec527fdcd78da6e9245c21a381e1abaa0f2b62b186bcac1a1' }
    foreach ($file in 'karibako.sigstore.json', 'sigstore-trusted-root.jsonl', $gh) {
        $dest = Join-Path $Stage $file
        $uri = if ($file -eq $gh) { "https://github.com/cli/cli/releases/download/v2.106.1/$file" }
            else { "https://github.com/junzhengca/karibako/releases/download/$Tag/$file" }
        try {
            if ($AssetDirectory) { Copy-Item -LiteralPath (Join-Path $AssetDirectory $file) -Destination $dest }
            else { Invoke-WebRequest -UseBasicParsing -TimeoutSec 300 -Uri $uri -OutFile $dest }
        } catch { throw "The release signature check needs $file. $($_.Exception.Message)" }
        if ($pins[$file] -and (Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash -ne $pins[$file]) {
            throw "$file does not match its pinned SHA-256."
        }
    }
    $tool = Join-Path $Stage 'gh'
    Expand-Archive -LiteralPath (Join-Path $Stage $gh) -DestinationPath $tool
    $identity = "https://github.com/junzhengca/karibako/.github/workflows/release.yml@refs/tags/$Tag"
    # A private configuration keeps the user's GitHub CLI settings out of the check.
    $names = 'GH_CONFIG_DIR', 'XDG_STATE_HOME', 'XDG_DATA_HOME', 'XDG_CACHE_HOME', 'GH_HOST', 'GH_TELEMETRY', 'GH_NO_UPDATE_NOTIFIER'
    $saved = @{}
    foreach ($name in $names) { $saved[$name] = [Environment]::GetEnvironmentVariable($name) }
    try {
        foreach ($name in $names[0..3]) { [Environment]::SetEnvironmentVariable($name, $tool) }
        $env:GH_HOST = $null
        $env:GH_TELEMETRY = 'false'
        $env:GH_NO_UPDATE_NOTIFIER = '1'
        & (Join-Path $tool 'bin\gh.exe') attestation verify $Archive --bundle (Join-Path $Stage 'karibako.sigstore.json') `
            --custom-trusted-root (Join-Path $Stage 'sigstore-trusted-root.jsonl') --repo junzhengca/karibako `
            --cert-identity $identity --source-ref "refs/tags/$Tag" `
            --cert-oidc-issuer https://token.actions.githubusercontent.com --deny-self-hosted-runners | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "$(Split-Path -Leaf $Archive) is not signed by $identity." }
    } finally {
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    }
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

function Test-KaribakoRetainedFiles([string]$Directory, [string]$Manifest, [string[]]$Required) {
    $seen = @{}
    foreach ($line in (Get-Content -LiteralPath $Manifest)) {
        if ($line -notmatch '^([0-9a-f]{64})  ([a-z0-9][a-z0-9._+-]*)$' -or $seen.ContainsKey($Matches[2])) {
            return $false
        }
        $expected, $name = $Matches[1], $Matches[2]
        $path = Join-Path $Directory $name
        $file = Get-Item -LiteralPath $path -ErrorAction SilentlyContinue
        if (!$file -or $file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
            (Get-FileHash -LiteralPath $path).Hash -ne $expected) { return $false }
        $seen[$name] = $true
    }
    foreach ($name in $Required) { if (!$seen.ContainsKey($name)) { return $false } }
    return $seen.Count -gt 0
}

function Get-KaribakoRetainedVersion([string]$Directory) {
    $manifest = Join-Path $Directory 'SHA256SUMS'
    $file = Get-Item -LiteralPath $manifest -ErrorAction SilentlyContinue
    if (!$file -or $file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { return }
    $hash = (Get-FileHash -LiteralPath $manifest).Hash.Substring(0, 16)
    if ((Split-Path -Leaf $Directory) -ne "windows-amd64-$hash") { return }
    if (!(Test-KaribakoRetainedFiles $Directory $manifest @('karibako.exe', 'guestbridge', 'guestbridge.exe', 'apks.sha256'))) { return }
    $apks = Get-Item -LiteralPath (Join-Path $Directory 'apks') -ErrorAction SilentlyContinue
    if (!$apks -or !$apks.PSIsContainer -or ($apks.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        !(Test-KaribakoRetainedFiles $apks.FullName (Join-Path $Directory 'apks.sha256') @())) { return }
    $version = & (Join-Path $Directory 'karibako.exe') version
    if ($LASTEXITCODE -eq 0) { $version }
}

function Select-KaribakoVersion([string]$Version, [switch]$Check) {
    $root = Join-Path $env:LOCALAPPDATA 'Programs\Karibako'
    $previousPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $owned = '^' + [regex]::Escape($root.TrimEnd('\')) + '\\windows-amd64-[a-f0-9]{16}$'
    $active = $previousPath -split ';' | ForEach-Object {
        [Environment]::ExpandEnvironmentVariables($_.Trim().Trim('"')).TrimEnd('\')
    } | Where-Object { $_ -match $owned } | Select-Object -First 1
    if (!$active) { throw "No active managed Karibako installation at $root." }
    $activeVersion = Get-KaribakoRetainedVersion $active
    if (!$activeVersion) { $activeVersion = "unknown" }

    $matching = @(Get-ChildItem -LiteralPath $root -Directory | Where-Object {
        $_.FullName -match $owned -and !($_.Attributes -band [IO.FileAttributes]::ReparsePoint) -and
            (Get-KaribakoRetainedVersion $_.FullName) -ceq $Version
    })
    if ($matching.Count -eq 0) { throw "No verified retained installation for $Version at $root." }
    if ($matching.Count -ne 1) { throw "Multiple different installations are retained for $Version at $root." }
    $bin = $matching[0].FullName
    # Retained releases must implement the compatibility report before selection.
    Invoke-KaribakoCompatibility -Cli (Join-Path $bin 'karibako.exe') -ActiveVersion $activeVersion -Tag $Version -Check
    if ($Check -or $bin -eq $active) { return }
    if ([Environment]::GetEnvironmentVariable('Path', 'User') -cne $previousPath) {
        throw 'The user PATH changed during verification. Retry selection.'
    }
    Set-KaribakoUserEnvironment -Root $root -Bin $bin -PathOnly
    $env:Path = Get-KaribakoPath $env:Path $root $bin
    Write-Host "Selected Karibako $Version at $bin."
}

function Install-Karibako([string]$AssetDirectory, [switch]$Check, [string]$SelectVersion) {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    $PSNativeCommandUseErrorActionPreference = $false
    if ($env:OS -ne 'Windows_NT' -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $env:PROCESSOR_ARCHITEW6432) {
        throw 'Run this installer in x64 PowerShell on Windows 11 x64.'
    }
    if ($SelectVersion) {
        if ($AssetDirectory) { throw '-SelectVersion uses installed files and cannot be combined with -AssetDirectory.' }
        if ($SelectVersion -notmatch '^[a-z0-9][a-z0-9._-]*$') { throw 'Invalid retained version.' }
        Select-KaribakoVersion $SelectVersion -Check:$Check
        return
    }
    $tag = 'v0.2-beta'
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
        if ((Compare-KaribakoVersion $tag $activeVersion) -eq -1) { Write-Warning "Karibako $tag is older than the active $activeVersion." }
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
        Test-KaribakoSignature $stage.FullName $archive $hash $tag $AssetDirectory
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

if ($MyInvocation.InvocationName -ne '.') { Install-Karibako -AssetDirectory $AssetDirectory -Check:$Check -SelectVersion $SelectVersion }
