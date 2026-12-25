param(
    [switch] $VerifyExample
)

$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
    npm --prefix frontend ci --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'Installing frontend dependencies failed.' }

    & ./build/generate-bindings.ps1

    npm --prefix frontend run typecheck
    if ($LASTEXITCODE -ne 0) { throw 'Frontend type checking failed.' }

    npm --prefix frontend run build
    if ($LASTEXITCODE -ne 0) { throw 'Building frontend assets failed.' }

    go test ./...
    if ($LASTEXITCODE -ne 0) { throw 'Go tests failed.' }

    $binaryPath = './bin/m00a/CodexPromptEnhancer.exe'
    go build -o $binaryPath .
    if ($LASTEXITCODE -ne 0) { throw 'Building the Windows sample failed.' }

    if ($VerifyExample) {
        & $binaryPath --verify-example
        if ($LASTEXITCODE -ne 0) { throw 'The WebView2 sample failed.' }
    }
} finally {
    Pop-Location
}
