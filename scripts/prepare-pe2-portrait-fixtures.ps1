$ErrorActionPreference = 'Stop'

# Public CC-licensed real photographs used for inference and short-lived visual
# review. Inputs stay in ephemeral runner storage and are never committed or
# uploaded; an attributed artifact contains only generated comparison images.
$root = Join-Path $env:RUNNER_TEMP 'pe2-portrait-fixtures'
if (Test-Path $root) { Remove-Item $root -Recurse -Force }
New-Item $root -ItemType Directory -Force | Out-Null

$fixtures = @(
  @{
    Name = 'portrait-cc-by-2.0.jpg'
    Url = 'https://upload.wikimedia.org/wikipedia/commons/8/8e/Face_portrait_%2850242061457%29.jpg'
    Bytes = 318215
    Sha1 = '4d3b649c49b879482af58c8634a6bd14a86fdf65'
  },
  @{
    Name = 'two-faces-cc-by-sa-4.0.jpg'
    Url = 'https://upload.wikimedia.org/wikipedia/commons/2/2a/Human_faces.jpg'
    Bytes = 308325
    Sha1 = 'e4b4d738f03ef89788a6a18922e6e140d139f494'
  },
  @{
    Name = 'portrait-woman-cc-by-2.0.jpg'
    Url = 'https://upload.wikimedia.org/wikipedia/commons/0/01/Portrait-of-a-woman.jpg'
    Bytes = 857573
    Sha1 = 'f0fa4a68a171fafe466306fd9ecf00badbe5257d'
  },
  @{
    Name = 'bearded-man-cc-by-sa-4.0.jpg'
    Url = 'https://upload.wikimedia.org/wikipedia/commons/c/c0/Bearded_Man.jpg'
    Bytes = 3144649
    Sha1 = '30c7813a37f1e28c0877e1028205007f87b91889'
  }
)

foreach ($fixture in $fixtures) {
  $path = Join-Path $root $fixture.Name
  $downloaded = $false
  for ($attempt = 1; $attempt -le 5; $attempt++) {
    try {
      Invoke-WebRequest -Uri $fixture.Url -OutFile $path -UserAgent 'ApexVoid-Photobooth-CI/1.0 (https://github.com/st-mich43l/apexvoid-photobooth)' -TimeoutSec 90
      $downloaded = $true
      break
    }
    catch {
      if ($attempt -eq 5) { throw }
      $delay = [Math]::Min(120, [Math]::Pow(2, $attempt) * 5)
      $response = $_.Exception.Response
      if ($null -ne $response -and $null -ne $response.Headers) {
        $retryAfter = $response.Headers['Retry-After']
        if ($retryAfter -match '^\d+$') { $delay = [Math]::Max($delay, [Math]::Min(120, [int]$retryAfter)) }
      }
      Write-Warning "Download failed for $($fixture.Name) (attempt $attempt/5); retrying in $delay seconds."
      Start-Sleep -Seconds $delay
    }
  }
  if (-not $downloaded) { throw "Unable to download public portrait fixture $($fixture.Name)" }
  $item = Get-Item $path
  $sha1 = (Get-FileHash $path -Algorithm SHA1).Hash.ToLowerInvariant()
  if ($item.Length -ne $fixture.Bytes) { throw "Portrait fixture size mismatch for $($fixture.Name)" }
  if ($sha1 -ne $fixture.Sha1) { throw "Portrait fixture checksum mismatch for $($fixture.Name)" }
  $sha256 = (Get-FileHash $path -Algorithm SHA256).Hash.ToLowerInvariant()
  Write-Host "Verified ephemeral fixture $($fixture.Name): $($item.Length) bytes; SHA-256 $sha256"
}

Write-Host "Fixtures are in ephemeral runner storage: $root"
