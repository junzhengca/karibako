$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$PSNativeCommandUseErrorActionPreference = $false

function Checked ($Command, [string[]]$Arguments) {
    & $Command @Arguments
    if ($LASTEXITCODE) { throw "$Command exited $LASTEXITCODE" }
}

$version = 'v0.1-alpha'
.\scripts\build.ps1 -Version $version
$assets = (Resolve-Path .\build).Path
$install = (Resolve-Path .\install.ps1).Path
$fixture = Join-Path $env:RUNNER_TEMP 'kb218-public-installer'
$null = New-Item -ItemType Directory -Path $fixture
$process = @{}
foreach ($name in 'Path', 'LOCALAPPDATA', 'KARIBAKO_HOME', 'KARIBAKO_QEMU_DIR') {
    $process[$name] = [Environment]::GetEnvironmentVariable($name)
}
$registry = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
$saved = @{}
foreach ($name in 'Path','KARIBAKO_QEMU_DIR') {
    if ($registry.GetValueNames() -contains $name) {
        $saved[$name] = @{
            Value = $registry.GetValue($name, $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            Kind = $registry.GetValueKind($name)
        }
    }
}
try {
    $env:KARIBAKO_HOME = Join-Path $fixture 'clean-data'
    $env:LOCALAPPDATA = Join-Path $fixture 'clean-local'
    Remove-Item Env:\KARIBAKO_QEMU_DIR -ErrorAction SilentlyContinue
    if ((Get-Command qemu-system-x86_64.exe -CommandType Application -ErrorAction SilentlyContinue) -or
        (Test-Path (Join-Path $env:ProgramFiles 'qemu\qemu-system-x86_64.exe'))) {
        throw 'The clean installer proof requires a runner without preinstalled QEMU.'
    }
    $marker = Join-Path $fixture 'unrelated-path-entry'
    $env:Path += ";$marker"
    & $install -AssetDirectory $assets
    $clean = (Get-Command karibako.exe -CommandType Application).Source
    $qemu = $env:KARIBAKO_QEMU_DIR
    if (!$clean.StartsWith($env:LOCALAPPDATA) -or !$qemu.StartsWith($env:LOCALAPPDATA) -or
        (Checked $clean @('version')) -cne $version -or ($env:Path -split ';') -notcontains $marker) {
        throw 'Clean public bootstrap did not activate the candidate and preserve PATH.'
    }
    Checked $clean @('doctor','--json')
    Write-Host 'KARIBAKO-STRICT-HTTPS-CLEAN-INSTALL-PASSED'

    $env:KARIBAKO_HOME = Join-Path $fixture 'upgrade-data'
    $env:LOCALAPPDATA = Join-Path $fixture 'upgrade-local'
    $env:Path = $process.Path + ";$marker"
    $env:KARIBAKO_QEMU_DIR = $qemu
    & $install
    $previous = (Get-Command karibako.exe -CommandType Application).Source
    Checked $previous @('create','previous','--offline','--memory','512','--disk','2')
    Checked $previous @('exec','previous','--','sh','-c','echo pinned-https > /artifacts/proof.txt')
    $before = (Checked $previous @('inspect','previous') | Out-String) | ConvertFrom-Json
    $destroyed = $false
    try {
        & $install -AssetDirectory $assets
        $candidate = (Get-Command karibako.exe -CommandType Application).Source
        if ($candidate -eq $previous -or !(Test-Path $previous) -or ($env:Path -split ';') -notcontains $marker) {
            throw 'Public bootstrap lost the previous CLI or PATH entry.'
        }
        $after = (Checked $candidate @('inspect','previous') | Out-String) | ConvertFrom-Json
        if ($before.id -ne $after.id -or (Checked $candidate @('exec','previous','--','cat','/artifacts/proof.txt')) -ne 'pinned-https') {
            throw 'Candidate could not reconnect to the old live sandbox with its original data.'
        }
        Write-Host 'KARIBAKO-STRICT-HTTPS-LIVE-UPGRADE-PASSED'
        Checked $candidate @('destroy','previous','--discard')
        $destroyed = $true
    } finally {
        if (!$destroyed) {
            try { & $previous stop previous --force 2>$null | Out-Null } catch {}
        }
    }
} finally {
    foreach ($name in $process.Keys) {
        [Environment]::SetEnvironmentVariable($name, $process[$name], 'Process')
    }
    foreach ($name in 'Path','KARIBAKO_QEMU_DIR') {
        if ($saved.ContainsKey($name)) { $registry.SetValue($name, $saved[$name].Value, $saved[$name].Kind) }
        else { $registry.DeleteValue($name, $false) }
    }
    $registry.Dispose()
}
