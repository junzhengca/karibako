#ps1_sysnative
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

function Find-SeedDrive {
    foreach ($drive in [IO.DriveInfo]::GetDrives()) {
        try {
            if ($drive.IsReady -and $drive.VolumeLabel -eq 'CIDATA') {
                return $drive.RootDirectory.FullName.TrimEnd('\')
            }
        } catch {}
    }
    throw 'CIDATA seed volume not found'
}

function Find-SeedFile([string]$Root, [string[]]$Names) {
    foreach ($name in $Names) {
        $p = Join-Path $Root $name
        if (Test-Path -LiteralPath $p -PathType Leaf) { return $p }
    }
    throw "Missing seed file ($($Names -join ', ')) on $Root"
}

function Set-StrictAcl([string]$Path, [string[]]$Grants) {
    & icacls.exe $Path /inheritance:r /grant:r @Grants | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "icacls failed for $Path (exit $LASTEXITCODE)" }
}

$seed = Find-SeedDrive
$restore = Test-Path -LiteralPath (Join-Path $seed 'restore') -PathType Leaf
$metaPath = Find-SeedFile $seed @('meta-data', 'META-DATA', 'META_DATA')
$metaText = Get-Content -Raw -LiteralPath $metaPath
$instanceId = ''
foreach ($line in ($metaText -split "`r?`n")) {
    if ($line -match '^instance-id:\s*(.+)$') {
        $instanceId = $Matches[1].Trim()
        break
    }
}
if (!$instanceId) { throw 'instance-id missing from meta-data' }

$programData = if ($env:ProgramData) { $env:ProgramData } else { 'C:\ProgramData' }
$kbDir = Join-Path $programData 'Karibako'
$sshDir = Join-Path $programData 'ssh'
$marker = Join-Path $kbDir 'provisioned'
if ((Test-Path -LiteralPath $marker -PathType Leaf) -and ((Get-Content -Raw -LiteralPath $marker).Trim() -eq $instanceId)) {
    exit 0
}

$null = New-Item -ItemType Directory -Force -Path $kbDir, $sshDir, 'C:\workspace', 'C:\artifacts'

# Create unprivileged local user "agent" with an unusable random password.
$existing = Get-LocalUser -Name 'agent' -ErrorAction SilentlyContinue
if (!$existing) {
    $bytes = New-Object byte[] 32
    [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    $pw = ConvertTo-SecureString ([Convert]::ToBase64String($bytes) + '!aA1') -AsPlainText -Force
    New-LocalUser -Name 'agent' -Password $pw -PasswordNeverExpires -UserMayNotChangePassword -Description 'Karibako unprivileged guest user' | Out-Null
}
# Ensure "agent" is in Users (S-1-5-32-545) and not Administrators (S-1-5-32-544).
$agentUser = Get-LocalUser -Name 'agent'
$agentSid = '*' + $agentUser.SID.Value
try { Remove-LocalGroupMember -SID 'S-1-5-32-544' -Member $agentUser.SID -ErrorAction SilentlyContinue } catch {}
try { Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $agentUser.SID -ErrorAction SilentlyContinue } catch {}

$authDest = Join-Path $kbDir 'authorized_keys'
$hostKeyDest = Join-Path $sshDir 'karibako_host_key'
$servicesDest = Join-Path $kbDir 'services.json'
$bridgeDest = Join-Path $kbDir 'karibako-guestbridge.exe'

Copy-Item -LiteralPath (Find-SeedFile $seed @('authorized', 'AUTHORIZED')) -Destination $authDest -Force
Copy-Item -LiteralPath (Find-SeedFile $seed @('hostkey', 'HOSTKEY')) -Destination $hostKeyDest -Force
Copy-Item -LiteralPath (Find-SeedFile $seed @('services', 'SERVICES')) -Destination $servicesDest -Force

$svc = Get-Service -Name 'KaribakoGuestBridge' -ErrorAction SilentlyContinue
if ($restore) {
    # The restored copy's existing service carries the isolated host's key check.
    if (!$svc -or !(Test-Path -LiteralPath $bridgeDest -PathType Leaf)) {
        throw 'Cannot restore a checkpoint without an existing Karibako guest bridge'
    }
} else {
    if ($svc -and $svc.Status -ne 'Stopped') {
        Stop-Service -Name 'KaribakoGuestBridge' -Force -ErrorAction SilentlyContinue
    }
    Copy-Item -LiteralPath (Find-SeedFile $seed @('guestbridge.exe', 'GUESTBRIDGE.EXE', 'GUESTBRI.EXE')) -Destination $bridgeDest -Force
}

Set-StrictAcl $kbDir @('*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', "${agentSid}:(RX)")
Set-StrictAcl $authDest @('*S-1-5-18:F', '*S-1-5-32-544:F', "${agentSid}:R")
Set-StrictAcl $hostKeyDest @('*S-1-5-18:F', '*S-1-5-32-544:F')
Set-StrictAcl $servicesDest @('*S-1-5-18:F', '*S-1-5-32-544:F')
Set-StrictAcl $bridgeDest @('*S-1-5-18:F', '*S-1-5-32-544:F', "${agentSid}:RX")
Set-StrictAcl 'C:\workspace' @('*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', "${agentSid}:(OI)(CI)F")
# Git verifies repository ownership even when the agent can write via the ACL.
& icacls.exe 'C:\workspace' /setowner $agentSid | Out-Null
if ($LASTEXITCODE -ne 0) { throw "Set workspace owner failed (exit $LASTEXITCODE)" }
Set-StrictAcl 'C:\artifacts' @('*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', "${agentSid}:(OI)(CI)F")

$sshdConfig = @"
ListenAddress 127.0.0.1
HostKey __PROGRAMDATA__/ssh/karibako_host_key
AllowUsers agent
AuthenticationMethods publickey
PasswordAuthentication no
KbdInteractiveAuthentication no
AllowTcpForwarding local
PermitOpen 127.0.0.1:*
AllowStreamLocalForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
AuthorizedKeysFile __PROGRAMDATA__/Karibako/authorized_keys
Subsystem sftp sftp-server.exe
"@
[IO.File]::WriteAllText((Join-Path $sshDir 'sshd_config'), $sshdConfig, [Text.UTF8Encoding]::new($false))

$sshdExe = Join-Path $env:SystemRoot 'System32\OpenSSH\sshd.exe'
if (!(Test-Path -LiteralPath $sshdExe -PathType Leaf)) {
    $cmd = Get-Command sshd.exe -ErrorAction Stop | Select-Object -First 1
    $sshdExe = $cmd.Source
}
& $sshdExe -t -f (Join-Path $sshDir 'sshd_config')
if ($LASTEXITCODE -ne 0) { throw "sshd_config validation failed (exit $LASTEXITCODE)" }

Set-Service -Name 'sshd' -StartupType Automatic
Restart-Service -Name 'sshd' -Force

if (!$restore) {
    if (!(Get-Service -Name 'KaribakoGuestBridge' -ErrorAction SilentlyContinue)) {
        & sc.exe create KaribakoGuestBridge binPath= "`"$bridgeDest`"" start= auto obj= LocalSystem | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "sc create KaribakoGuestBridge failed (exit $LASTEXITCODE)" }
    } else {
        & sc.exe config KaribakoGuestBridge binPath= "`"$bridgeDest`"" start= auto obj= LocalSystem | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "sc config KaribakoGuestBridge failed (exit $LASTEXITCODE)" }
    }
    & sc.exe failure KaribakoGuestBridge reset= 60 actions= restart/1000/restart/2000/restart/5000 | Out-Null
}
Start-Service -Name 'KaribakoGuestBridge'

[IO.File]::WriteAllText($marker, $instanceId, [Text.UTF8Encoding]::new($false))
Set-StrictAcl $marker @('*S-1-5-18:F', '*S-1-5-32-544:F')
