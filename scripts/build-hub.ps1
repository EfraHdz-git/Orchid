# Builds the Linux hub binary from a Windows checkout.
#
# Why the rewrite step: OneDrive turns synced files into reparse points,
# which Go (1.23+) reports as irregular and go:embed silently skips. A hub
# once shipped without its console stylesheet that way. Rewriting the
# console files right before the build makes them plain files again, and
# the embed test fails the build if anything is still missing.
param([string]$Out = "C:\tmp\owlid-linux", [switch]$Console)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
if ($Console) {
    Push-Location web/console
    # Vite writes warnings to stderr (for example, assets the hub serves at
    # runtime); only the exit code decides whether the build failed.
    $ErrorActionPreference = "Continue"
    npm run build 2>&1 | Out-Host
    $ErrorActionPreference = "Stop"
    if ($LASTEXITCODE) { throw "console build failed" }
    Pop-Location
}
Get-ChildItem internal/hub/console/dist -Recurse -File | ForEach-Object {
    $bytes = [IO.File]::ReadAllBytes($_.FullName)
    Remove-Item $_.FullName -Force
    [IO.File]::WriteAllBytes($_.FullName, $bytes)
}
$env:OWLID_CHECK_EMBED = "1"
go test ./internal/hub -run ConsoleAssets -count=1
if ($LASTEXITCODE) { throw "console assets are not all embedded" }
$env:GOOS = "linux"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
try { go build -a -trimpath -o $Out ./cmd/owlid } finally { Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED }
if ($LASTEXITCODE) { throw "build failed" }
Write-Output "built $Out"
