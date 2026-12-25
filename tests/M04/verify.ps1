param([switch] $KeepEvidence)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$repoPath = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runId = [Guid]::NewGuid().ToString('N')
$testPath = Join-Path $PSScriptRoot ('.probe-' + $runId)
$goSource = Join-Path $repoPath ('src/internal/manager/editor/.probe-' + $runId)
New-Item -ItemType Directory -Path $testPath, $goSource | Out-Null

try {
    Push-Location $repoPath
    try {
        $vitePath = Join-Path $repoPath 'src/frontend/node_modules/vite/bin/vite.js'
        $env:M04_PROBE_CACHE = Join-Path $testPath 'vite-cache'
        node $vitePath build --config tests/M04/vite.config.mjs --outDir (Join-Path $testPath 'dist') --logLevel error
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'probe.go') -Destination (Join-Path $goSource 'main.go')
        $programPath = Join-Path $testPath 'probe.exe'
        go -C src build -o $programPath ('./internal/manager/editor/.probe-' + $runId)
        & $programPath $testPath
    } finally {
        Remove-Item Env:M04_PROBE_CACHE -ErrorAction SilentlyContinue
        Pop-Location
    }
} finally {
    # Delete only the unique paths this run created.
    foreach ($folder in @($goSource, $testPath)) {
        if ($KeepEvidence -and $folder -eq $testPath) { continue }
        $target = (Resolve-Path -LiteralPath $folder).Path
        if ($target -eq $folder -and $target.StartsWith($repoPath + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) {
            $deadline = [DateTime]::UtcNow.AddSeconds(8)
            do {
                try {
                    Remove-Item -LiteralPath $target -Recurse -Force
                    break
                } catch {
                    if ([DateTime]::UtcNow -ge $deadline) {
                        Write-Warning "Could not clean up $target after WebView2 shutdown"
                        break
                    }
                    Start-Sleep -Milliseconds 200
                }
            } while (Test-Path -LiteralPath $target)
        }
    }
}
