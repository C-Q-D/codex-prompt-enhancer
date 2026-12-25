$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $wailsVersion = go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3
    if ($LASTEXITCODE -ne 0) { throw 'Cannot determine the pinned Wails version.' }

    go run "github.com/wailsapp/wails/v3/cmd/wails3@$wailsVersion" generate bindings -ts -i -f=-tags=bindings .
    if ($LASTEXITCODE -ne 0) { throw 'Wails binding generation failed.' }
} finally {
    Pop-Location
}
