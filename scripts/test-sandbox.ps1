# Runs two real Windows/WHPX sandboxes. Pass -BaseImage to run fully offline.
param(
    [string]$Karibako = (Join-Path $PSScriptRoot '..\build\karibako.exe'),
    [string]$BaseImage
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$Karibako = (Resolve-Path -LiteralPath $Karibako).Path
$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
$fixture = Join-Path $tempRoot ('karibako-test-' + [guid]::NewGuid().ToString('N'))
$oldHome = $env:KARIBAKO_HOME
$passed = $false
$forward = $null

function Invoke-Kb {
    & $Karibako @args
    if ($LASTEXITCODE -ne 0) { throw "karibako $($args -join ' ') exited $LASTEXITCODE" }
}
function Invoke-Git {
    & git @args
    if ($LASTEXITCODE -ne 0) { throw "git $($args -join ' ') exited $LASTEXITCODE" }
}

try {
    if (!$BaseImage) { $BaseImage = Invoke-Kb image pull }
    $env:KARIBAKO_HOME = Join-Path $fixture 'state'
    $images = New-Item -ItemType Directory -Force (Join-Path $env:KARIBAKO_HOME 'images')
    Copy-Item -LiteralPath $BaseImage -Destination (Join-Path $images.FullName 'nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2')

    $repo = (New-Item -ItemType Directory (Join-Path $fixture 'source checkout')).FullName
    Invoke-Git -C $repo init -q
    Set-Content -LiteralPath (Join-Path $repo 'tracked.txt') -Value 'baseline' -Encoding Ascii
    Invoke-Git -C $repo add tracked.txt
    Invoke-Git -C $repo -c user.name=fixture -c user.email=fixture@localhost -c commit.gpgSign=false commit -qm baseline
    Set-Content -LiteralPath (Join-Path $repo 'private.txt') -Value 'host-only' -Encoding Ascii

    $bootIDs = foreach ($name in 'one', 'two') {
        Invoke-Kb create $name --repo $repo --offline --memory 512 --disk 2 | Out-Host
        Invoke-Kb exec $name '--' sh -ec 'test ! -e private.txt; test -w /artifacts; test ! -r /dev/sr0'
        if ((Invoke-Kb exec $name '--' id -un) -ne 'agent') { throw 'Wrong guest account' }
        if ((Invoke-Kb exec $name '--' ls /sys/class/net) -ne 'lo') { throw 'Unexpected network adapter' }
        $df = @(Invoke-Kb exec $name '--' df -kP /workspace)
        $blocks = [int64](($df[-1].Trim() -split '\s+')[1])
        if ($blocks -lt 1800000 -or $blocks -gt 2097152) { throw "Unexpected root filesystem capacity for a 2 GiB disk: $blocks KiB" }
        Write-Host "$name /workspace capacity: $blocks KiB"
        Invoke-Kb exec $name '--' cat /proc/sys/kernel/random/boot_id
    }
    if ($bootIDs.Count -ne 2 -or $bootIDs[0] -eq $bootIDs[1]) { throw 'Expected two independent guest kernels' }
    Invoke-Kb exec one '--' sh -ec 'echo edited > tracked.txt; echo recovered > /artifacts/result.txt'
    if ((Invoke-Kb exec two '--' cat tracked.txt) -ne 'baseline') { throw 'Sandbox edits reached its peer' }
    if ((Get-Content -LiteralPath (Join-Path $repo 'tracked.txt')) -ne 'baseline') { throw 'Sandbox edits reached the source checkout' }
    $guardLog = Join-Path $fixture 'destroy.err'
    $guard = Start-Process -FilePath $Karibako -ArgumentList 'destroy','one' -PassThru -Wait -WindowStyle Hidden -RedirectStandardError $guardLog
    if ($guard.ExitCode -eq 0 -or (Get-Content -LiteralPath $guardLog -Raw) -notmatch 'unexported work') {
        throw 'Expected destroy to refuse the unexported change'
    }
    Invoke-Kb exec one '--' git add tracked.txt
    Invoke-Kb exec one '--' git commit -qm edited
    $head = Invoke-Kb exec one '--' git rev-parse HEAD

    Invoke-Kb stop one
    if ((Invoke-Kb inspect one | ConvertFrom-Json).running) { throw 'Stopped VM still reports running' }
    Invoke-Kb start one
    if ((Invoke-Kb exec one '--' cat /proc/sys/kernel/random/boot_id) -eq $bootIDs[0]) { throw 'Guest did not reboot' }
    if ((Invoke-Kb exec one '--' git rev-parse HEAD) -ne $head) { throw 'Commit was lost on restart' }

    Invoke-Kb exec one '--' sh -ec 'busybox nc -l -p 8090 -s 127.0.0.1 -e /bin/cat </dev/null >/dev/null 2>&1 &'
    $log = Join-Path $fixture 'forward.log'
    $forward = Start-Process -FilePath $Karibako -ArgumentList 'forward','one','0','8090' -WindowStyle Hidden -RedirectStandardOutput $log -RedirectStandardError (Join-Path $fixture 'forward.err') -PassThru
    $deadline = [DateTime]::UtcNow.AddSeconds(15)
    do {
        if ($forward.HasExited) { throw "Forward exited $($forward.ExitCode)" }
        $endpoint = Get-Content -LiteralPath $log -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($endpoint -match '^127\.0\.0\.1:[1-9][0-9]*$') { break }
        Start-Sleep -Milliseconds 100
    } while ([DateTime]::UtcNow -lt $deadline)
    if ($endpoint -notmatch '^127\.0\.0\.1:[1-9][0-9]*$') { throw 'Forward failed to publish a loopback listener' }
    $tcp = [Net.Sockets.TcpClient]::new()
    try {
        $tcp.Connect('127.0.0.1', [int]($endpoint.Split(':')[1]))
        $stream = $tcp.GetStream()
        $stream.ReadTimeout = 10000
        $stream.WriteTimeout = 10000
        $message = [Text.Encoding]::ASCII.GetBytes(([guid]::NewGuid().ToString('N') + "`n"))
        $stream.Write($message, 0, $message.Length)
        $echo = [IO.StreamReader]::new($stream).ReadLine()
        if ($echo -ne [Text.Encoding]::ASCII.GetString($message).Trim()) { throw 'TCP forward did not echo the guest request' }
    } finally { $tcp.Dispose() }
    $forward.Kill()
    $forward.WaitForExit()

    $export = Invoke-Kb export one --commits --artifacts
    $staging = Join-Path $env:KARIBAKO_HOME 'staging.git'
    if ((Invoke-Git -C $staging rev-parse refs/heads/one) -ne $head) { throw 'Exported commit differs' }
    $artifacts = @(Get-ChildItem -LiteralPath $export -Recurse -File -Filter result.txt)
    if ($artifacts.Count -ne 1 -or (Get-Content -LiteralPath $artifacts[0].FullName) -ne 'recovered') { throw 'Exported artifact differs' }
    Invoke-Kb destroy one

    Invoke-Kb exec two '--' sh -ec 'echo older > tracked.txt; git stash push -qm older; echo newer > tracked.txt; git stash push -qm newer'
    $older = Invoke-Kb exec two '--' git rev-parse 'stash@{1}'
    $newer = Invoke-Kb exec two '--' git rev-parse 'stash@{0}'
    Invoke-Kb export two --commits | Out-Host
    $guard = Start-Process -FilePath $Karibako -ArgumentList 'destroy','two' -PassThru -Wait -WindowStyle Hidden -RedirectStandardError $guardLog
    if ($guard.ExitCode -eq 0 -or (Get-Content -LiteralPath $guardLog -Raw) -notmatch [regex]::Escape($older)) {
        throw "Expected destroy to identify the older stash $older and preserve the VM"
    }
    if ((Invoke-Kb exec two '--' git show 'stash@{1}:tracked.txt') -ne 'older') { throw 'Older stash was lost' }
    Invoke-Kb exec two '--' git tag --no-sign saved-stash $older
    Invoke-Kb export two --commits | Out-Host
    Invoke-Kb destroy two
    if ((Invoke-Git -C $staging show "${older}:tracked.txt") -ne 'older' -or
        (Invoke-Git -C $staging show "${newer}:tracked.txt") -ne 'newer') { throw 'Stashes differ on the host' }
    if (@((Invoke-Kb list --json | ConvertFrom-Json).items).Count -gt 0) { throw 'Destroyed VM still listed' }
    $passed = $true
    Write-Host 'Passed two-VM isolation, cold restart, TCP forwarding, commit, stash and artifact recovery, and teardown.'
} finally {
    if ($forward -and !$forward.HasExited) { $forward.Kill(); $forward.WaitForExit() }
    if (!$passed -and $env:KARIBAKO_HOME -eq (Join-Path $fixture 'state')) {
        foreach ($name in 'one','two') {
            if (Test-Path -LiteralPath (Join-Path $env:KARIBAKO_HOME "instances\$name\instance.json")) {
                & $Karibako stop $name --force
            }
        }
        Write-Warning "Test files retained in $fixture"
    }
    $env:KARIBAKO_HOME = $oldHome
    if ($passed -and [IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($fixture)) -eq $tempRoot) {
        Remove-Item -LiteralPath $fixture -Recurse -Force
    }
}
