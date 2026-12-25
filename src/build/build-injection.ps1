$ErrorActionPreference = 'Stop'

$frontend = Join-Path $PSScriptRoot '../frontend'
npm --prefix $frontend run build:injection
if ($LASTEXITCODE -ne 0) { throw 'Building the Codex injection script failed.' }

$scriptPath = Join-Path $frontend 'injection/dist/codex.js'
Get-Item -LiteralPath $scriptPath | Select-Object -ExpandProperty FullName
