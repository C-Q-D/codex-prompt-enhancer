#Requires -Version 7.4
param([Parameter(Mandatory)][string]$CodexExe)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = (Resolve-Path "$PSScriptRoot/../../..").Path
$src = Join-Path $root 'src'
$virtual = Join-Path $src 'internal/enhance/sample/offline_probe_test.go'
if (Test-Path -LiteralPath $virtual) { throw "Overlay path occupied: $virtual" }
$run = New-Item -ItemType Directory -Path "$root/test-results/appserver/$([guid]::NewGuid())"
$overlay = Join-Path $run.FullName 'overlay.json'
@{Replace = @{$virtual = "$PSScriptRoot/offline_test.go"}} | ConvertTo-Json | Set-Content -LiteralPath $overlay
$previous = $env:CPE_TEST_CODEX_EXE
try {
    $env:CPE_TEST_CODEX_EXE = (Get-Item -LiteralPath $CodexExe).FullName
    go -C $src test "-overlay=$overlay" -count=1 -timeout 75s -v -run '^TestOfflineProbe(Body)?$' ./internal/enhance/sample
} finally {
    $env:CPE_TEST_CODEX_EXE = $previous
}
