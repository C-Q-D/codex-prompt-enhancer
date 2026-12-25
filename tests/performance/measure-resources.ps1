#Requires -Version 7.4
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateRange(1,2147483647)][int]$ProcessId,
    [ValidateRange(1,86400)][int]$Samples = 10,
    [ValidateRange(100,60000)][int]$IntervalMs = 1000,
    [string]$OutputPath = "$PSScriptRoot/../../test-results/resource/$([guid]::NewGuid()).csv"
)
$ErrorActionPreference = 'Stop'
$start = (Get-Process -Id $ProcessId).StartTime
$path = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
[void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($path))

function Get-ResourceSample {
    $root = Get-Process -Id $ProcessId
    if ($root.StartTime -ne $start) { throw '采样进程已被替换' }
    $members = @{$ProcessId = $root}
    # Only follow WebView2 children. Other descendants can belong to Codex itself.
    $views = Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" -Property ProcessId,ParentProcessId
    do {
        $before = $members.Count
        foreach ($view in $views) {
            $id = [int]$view.ProcessId
            $parent = $members[[int]$view.ParentProcessId]
            if (!$parent -or $members.ContainsKey($id)) { continue }
            $child = Get-Process -Id $id -ErrorAction SilentlyContinue
            if ($child -and $child.ProcessName -eq 'msedgewebview2' -and $child.StartTime -ge $parent.StartTime) {
                $members[$id] = $child
            }
        }
    } while ($members.Count -gt $before)
    if ($root.HasExited) { throw '采样进程已退出' }
    $time = [datetime]::UtcNow.ToString('o')
    foreach ($process in $members.Values) {
        if ($process.HasExited) { continue }
        [pscustomobject]@{
            TimeUtc = $time
            Id = $process.Id
            StartUtc = $process.StartTime.ToUniversalTime().ToString('o')
            Name = $process.ProcessName
            PrivateBytes = $process.PrivateMemorySize64
            WorkingSetBytes = $process.WorkingSet64
            Handles = $process.HandleCount
            CpuSeconds = $process.CPU
        }
    }
}

& {
    for ($i = 0; $i -lt $Samples; $i++) {
        if ($i) { Start-Sleep -Milliseconds $IntervalMs }
        $rows = @(Get-ResourceSample)
        $rows
        $private = ($rows | Measure-Object PrivateBytes -Sum).Sum
        Write-Host ('{0}  WebView2={1}  TotalPrivate={2:N2} MiB' -f $rows[0].TimeUtc, ($rows.Count - 1), ($private / 1MB))
    }
} | Export-Csv -LiteralPath $path -NoClobber -NoTypeInformation
$path
