# Windows PowerShell: reads .env in same directory then runs Go.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
if (!(Test-Path '.env')) { throw 'Copy .env.example to .env and edit SQL/MQTT values first.' }
foreach ($line in Get-Content '.env') {
    $raw = $line.Trim()
    if (!$raw -or $raw.StartsWith('#')) { continue }
    $pair = $raw.Split('=', 2)
    if ($pair.Length -eq 2) { [System.Environment]::SetEnvironmentVariable($pair[0].Trim(), $pair[1].Trim(), 'Process') }
}
go run ./cmd/ggi-sewing
