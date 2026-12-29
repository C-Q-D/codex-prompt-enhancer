#Requires -Version 7.4
param(
    [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true

if (-not $IsWindows -or [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
    throw 'Build the release with PowerShell 7.4 or newer on Windows x64.'
}

$targetEnvironment = @{
    GOOS = 'windows'
    GOARCH = 'amd64'
    GOAMD64 = 'v1'
    CGO_ENABLED = '0'
    GOWORK = 'off'
    GOFLAGS = '-mod=readonly'
}
$previousEnvironment = @{}
Push-Location (Join-Path $PSScriptRoot '..')
try {
    foreach ($name in $targetEnvironment.Keys) {
        $previousEnvironment[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $targetEnvironment[$name])
    }

    npm --prefix frontend ci --include=dev --no-fund
    & ./build/generate-bindings.ps1
    npm --prefix frontend run typecheck

    node ./build/release-assets.mjs
    if (-not $SkipTests) {
        go test -tags production ./...
    }

    $binaryPath = './bin/release/CodexPromptEnhancer.exe'
    go build -tags production -trimpath -buildvcs=false -ldflags '-s -w -H windowsgui' -o $binaryPath .
    Add-Type -Path "$PSScriptRoot/ReleaseIcon.cs"
    [ReleaseIcon]::Embed((Resolve-Path -LiteralPath $binaryPath).Path, "$PSScriptRoot/star-feather.ico")
    $binary = Get-Item -LiteralPath $binaryPath
    $sha256 = (Get-FileHash -LiteralPath $binaryPath -Algorithm SHA256).Hash
    Write-Output "$($binary.FullName) ($($binary.Length) bytes)"
    Write-Output "SHA256 $sha256"
} finally {
    foreach ($name in $previousEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name])
    }
    Pop-Location
}
