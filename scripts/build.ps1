# Build the native host, static guest, and a checksum-addressed Windows ZIP.
[CmdletBinding()]
param(
    [string]$Go,
    [string]$ApkSource,
    [switch]$Offline,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9+._-]{0,79}$')]
    [string]$Version = 'dev'
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'distribution.ps1')
$root = Split-Path -Parent $PSScriptRoot
if (!$Go) {
    $Go = Join-Path $root '.tools/go/bin/go.exe'
    if (!(Test-Path -LiteralPath $Go)) {
        $Go = (Get-Command go.exe -CommandType Application | Select-Object -First 1).Source
    }
}
$Go = (Get-Item -LiteralPath $Go).FullName
if ($ApkSource) { $ApkSource = (Get-Item -LiteralPath $ApkSource).FullName }
$build = Join-Path $root 'build'
$stage = New-StagingDirectory $build
$savedEnv = @{}
foreach ($key in 'GOOS', 'GOARCH', 'GOAMD64', 'CGO_ENABLED', 'GOPROXY', 'GOTOOLCHAIN') {
    $savedEnv[$key] = [Environment]::GetEnvironmentVariable($key)
}
Push-Location $root
try {
    $env:CGO_ENABLED = '0'
    $env:GOARCH = 'amd64'
    $env:GOAMD64 = 'v1'
    if ($Offline) {
        $env:GOPROXY = 'off'
        $env:GOTOOLCHAIN = 'local'
    }
    $commit, $buildDate = 'unknown', 'unknown'
    # The commit time keeps release archives reproducible.
    try {
        $head = & git rev-parse HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and $head) { $commit = $head }
        $date = & git log -1 --format=%cI 2>$null
        if ($LASTEXITCODE -eq 0 -and $date) { $buildDate = $date }
    } catch {
        # A source tree without git still builds; the metadata stays 'unknown'.
        Write-Verbose "Git metadata unavailable: $_"
    }
    $modules = @()
    foreach ($spec in @(
        @{ goos = 'windows'; cmd = 'karibako'; binary = 'karibako.exe'; linkFlags = @('-ldflags', "-X main.version=$Version -X main.commit=$commit -X main.buildDate=$buildDate") },
        @{ goos = 'linux';   cmd = 'guestbridge'; binary = 'guestbridge'; linkFlags = @() },
        @{ goos = 'windows'; cmd = 'guestbridge'; binary = 'guestbridge.exe'; linkFlags = @() }
    )) {
        $env:GOOS = $spec.goos
        & $Go build -mod=readonly -trimpath -buildvcs=false @($spec.linkFlags) -o (Join-Path $stage $spec.binary) "./cmd/$($spec.cmd)"
        if ($LASTEXITCODE -ne 0) { throw "Go build failed for $($spec.goos)/amd64 ($($spec.cmd))" }
        $modules += & $Go list -mod=readonly -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' "./cmd/$($spec.cmd)"
        if ($LASTEXITCODE -ne 0) { throw "Go dependency lookup failed for $($spec.cmd)" }
    }
    # Release signing (docs/releases.md): sign before SHA256SUMS so the checksums cover the signed file.
    if ($env:KARIBAKO_SIGN_CERT_SHA1) {
        $exe = Join-Path $stage 'karibako.exe'
        $signtool = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\signtool.exe" | Sort-Object FullName | Select-Object -Last 1
        if (!$signtool) { throw 'signtool.exe from the Windows SDK is required to sign karibako.exe' }
        $timestamp = if ($env:KARIBAKO_TIMESTAMP_URL) { $env:KARIBAKO_TIMESTAMP_URL } else { 'http://timestamp.digicert.com' }
        & $signtool.FullName sign /sha1 $env:KARIBAKO_SIGN_CERT_SHA1 /fd sha256 /tr $timestamp /td sha256 $exe
        if ($LASTEXITCODE -ne 0) { throw 'signtool failed to sign karibako.exe' }
        $signature = Get-AuthenticodeSignature -LiteralPath $exe
        if ($signature.Status -ne 'Valid' -or !$signature.TimeStamperCertificate) {
            throw "karibako.exe has no valid timestamped Authenticode signature: $($signature.Status) $($signature.StatusMessage)"
        }
        Write-Host "Signed karibako.exe by $($signature.SignerCertificate.Subject)"
    }
    $goRoot = & $Go env GOROOT
    if ($LASTEXITCODE -ne 0) { throw 'Cannot locate Go standard library licenses' }
    $notices = @("Go runtime and standard library, $(& $Go env GOVERSION)", (Get-Content -Raw -LiteralPath (Join-Path $goRoot 'LICENSE')), (Get-Content -Raw -LiteralPath (Join-Path $goRoot 'PATENTS')))
    foreach ($file in (Get-ChildItem -LiteralPath (Join-Path $goRoot 'src/vendor') -Recurse -File | Where-Object { $_.Name -in 'LICENSE', 'PATENTS' } | Sort-Object FullName)) {
        $notices += $file.FullName.Substring($goRoot.Length + 1).Replace('\', '/')
        $notices += Get-Content -Raw -LiteralPath $file.FullName
    }
    foreach ($line in ($modules | Where-Object { $_ } | Sort-Object -Unique)) {
        $module, $version, $dir = $line -split '\|', 3
        $notices += "$module $version (unmodified). Source: https://proxy.golang.org/$module/@v/$version.zip"
        $license = Join-Path $dir 'LICENSE'
        $notices += Get-Content -Raw -LiteralPath $license
        foreach ($extra in 'PATENTS', 'NOTICE') {
            $file = Join-Path $dir $extra
            if (Test-Path -LiteralPath $file) { $notices += Get-Content -Raw -LiteralPath $file }
        }
    }
    [IO.File]::WriteAllText((Join-Path $stage 'THIRD-PARTY.txt'), ($notices -join "`n`n"))
    Copy-Item -LiteralPath (Join-Path $root 'docs/setup.md'), (Join-Path $root 'internal/seed/apks.sha256') -Destination $stage
    foreach ($name in 'distribution.ps1', 'install.ps1', 'install-qemu.ps1') {
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot $name) -Destination $stage
    }
    Install-VerifiedApks -Manifest (Join-Path $stage 'apks.sha256') -Destination (Join-Path $build 'apks') -Source $ApkSource -Offline:$Offline
    $sums = foreach ($name in $ReleaseFiles) {
        $digest = (Get-FileHash -LiteralPath (Join-Path $stage $name)).Hash.ToLowerInvariant()
        "$digest  $name"
    }
    [IO.File]::WriteAllText((Join-Path $stage 'SHA256SUMS'), ($sums -join "`n") + "`n")

    Add-Type -AssemblyName System.IO.Compression
    $zipName = 'karibako-windows-amd64.zip'
    $stream = [IO.File]::Create((Join-Path $stage $zipName))
    try {
        $zip = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create)
        try {
            foreach ($name in ($ReleaseFiles + 'SHA256SUMS' | Sort-Object)) {
                $entry = $zip.CreateEntry($name, [IO.Compression.CompressionLevel]::Optimal)
                $entry.LastWriteTime = [DateTimeOffset]::new(2000, 1, 1, 0, 0, 0, [TimeSpan]::Zero)
                $output = $entry.Open()
                try {
                    $inputFile = [IO.File]::OpenRead((Join-Path $stage $name))
                    try { $inputFile.CopyTo($output) } finally { $inputFile.Dispose() }
                } finally { $output.Dispose() }
            }
        } finally { $zip.Dispose() }
    } finally { $stream.Dispose() }
    $zipHash = (Get-FileHash -LiteralPath (Join-Path $stage $zipName)).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText((Join-Path $stage "$zipName.sha256"), "$zipHash  $zipName`n")
    foreach ($name in 'karibako.exe', 'guestbridge', 'guestbridge.exe', $zipName, "$zipName.sha256") {
        Copy-Item -LiteralPath (Join-Path $stage $name) -Destination (Join-Path $build $name) -Force
    }
    Write-Host "Built $build\$zipName (SHA-256 $zipHash)"
} finally {
    Pop-Location
    foreach ($key in $savedEnv.Keys) { [Environment]::SetEnvironmentVariable($key, $savedEnv[$key]) }
    Remove-StagingDirectory $build $stage
}
