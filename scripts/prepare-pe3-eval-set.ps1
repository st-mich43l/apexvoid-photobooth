# PE-3.0 evaluation set: the public Wikimedia Commons photographs listed in
# internal/enhancement/vision/testdata/eval-manifest.json, fetched into ephemeral
# runner storage and verified by size and SHA-1. Nothing is committed or uploaded;
# the evidence artifact contains generated derivatives plus ATTRIBUTION.md.
#
# Usage: prepare-pe3-eval-set.ps1 [-Root <dir>]   (default: $RUNNER_TEMP\pe3-eval-set)
param([string]$Root = (Join-Path $env:RUNNER_TEMP 'pe3-eval-set'))
$ErrorActionPreference = 'Stop'

$manifest = Get-Content (Join-Path $PSScriptRoot '..\internal\enhancement\vision\testdata\eval-manifest.json') -Raw | ConvertFrom-Json
New-Item $Root -ItemType Directory -Force | Out-Null
$agent = 'ApexVoid-Photobooth-CI/1.0 (https://github.com/st-mich43l/apexvoid-photobooth)'

foreach ($image in $manifest.images) {
  $path = Join-Path $Root $image.file
  $valid = {
    if (-not (Test-Path $path)) { return $false }
    ((Get-Item $path).Length -eq $image.bytes) -and ((Get-FileHash $path -Algorithm SHA1).Hash.ToLowerInvariant() -eq $image.sha1)
  }
  if (& $valid) { Write-Host "Already present and verified: $($image.file)"; continue }
  $done = $false
  for ($attempt = 1; $attempt -le 6 -and -not $done; $attempt++) {
    try {
      Invoke-WebRequest -Uri $image.url -OutFile $path -UserAgent $agent -TimeoutSec 120
      $done = $true
    }
    catch {
      if ($attempt -eq 6) { throw "Unable to download $($image.file): $_" }
      $delay = [Math]::Min(120, [Math]::Pow(2, $attempt) * 5)
      $response = $_.Exception.Response
      if ($null -ne $response -and $null -ne $response.Headers) {
        $retryAfter = $response.Headers['Retry-After']
        if ($retryAfter -match '^\d+$') { $delay = [Math]::Max($delay, [Math]::Min(120, [int]$retryAfter)) }
      }
      Write-Warning "Download failed for $($image.file) (attempt $attempt/6); retrying in $delay seconds."
      Start-Sleep -Seconds $delay
    }
  }
  $item = Get-Item $path
  $sha1 = (Get-FileHash $path -Algorithm SHA1).Hash.ToLowerInvariant()
  if ($item.Length -ne $image.bytes) { throw "Size mismatch for $($image.file): $($item.Length) != $($image.bytes)" }
  if ($sha1 -ne $image.sha1) { throw "SHA-1 mismatch for $($image.file): $sha1" }
  Write-Host "Verified ephemeral evaluation photo $($image.file) ($($item.Length) bytes)"
}
Write-Host "Evaluation set is in ephemeral runner storage: $Root"
