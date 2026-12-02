$ErrorActionPreference = 'Stop'

$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$assetDir = Join-Path $repo 'internal\enhancement\vision\assets'
$vendorDir = Join-Path $repo 'internal\enhancement\vision\vendor'
$runtimeCommit = 'f31048612092d3eceaad4a034d88248a6c909678'
$runtimeUrl = "https://raw.githubusercontent.com/google-ai-edge/flutter_litert/$runtimeCommit/windows/libtensorflowlite_c-win.dll"
$runtimeSize = 4883968
$runtimeSha256 = '44d5d07fef8a4d5b7c58b8e8b283ec1e900081eb60464ee7ed96a18b662c1476'
$modelUrl = 'https://storage.googleapis.com/mediapipe-models/image_segmenter/selfie_multiclass_256x256/float32/1/selfie_multiclass_256x256.tflite'
$modelSha256 = 'c6748b1253a99067ef71f7e26ca71096cd449baefa8f101900ea23016507e0e0'
$detectorUrl = 'https://storage.googleapis.com/mediapipe-models/face_detector/blaze_face_short_range/float16/1/blaze_face_short_range.tflite'
$detectorSha256 = 'b4578f35940bf5a1a655214a1cce5cab13eba73c1297cd78e1a04c2380b0152f'
$detectorSize = 229746
$env:CL = '/nologo /O2 /MT /Brepro'

if (Test-Path $assetDir) { Remove-Item $assetDir -Recurse -Force }
New-Item $assetDir -ItemType Directory -Force | Out-Null
$runtimePath = Join-Path $assetDir 'libtensorflowlite_c-win.dll'
$modelPath = Join-Path $assetDir 'selfie_multiclass_256x256.tflite'
$detectorPath = Join-Path $assetDir 'blaze_face_short_range.tflite'

Invoke-WebRequest -Uri $runtimeUrl -OutFile $runtimePath
Invoke-WebRequest -Uri $modelUrl -OutFile $modelPath
Invoke-WebRequest -Uri $detectorUrl -OutFile $detectorPath
$runtimeActual = (Get-FileHash $runtimePath -Algorithm SHA256).Hash.ToLowerInvariant()
$modelActual = (Get-FileHash $modelPath -Algorithm SHA256).Hash.ToLowerInvariant()
$detectorActual = (Get-FileHash $detectorPath -Algorithm SHA256).Hash.ToLowerInvariant()
if ((Get-Item $runtimePath).Length -ne $runtimeSize) { throw "LiteRT runtime size mismatch: $((Get-Item $runtimePath).Length)" }
if ($runtimeActual -ne $runtimeSha256) { throw "LiteRT runtime checksum mismatch: $runtimeActual" }
if ($modelActual -ne $modelSha256) { throw "MediaPipe model checksum mismatch: $modelActual" }
if ((Get-Item $detectorPath).Length -ne $detectorSize) { throw "BlazeFace model size mismatch: $((Get-Item $detectorPath).Length)" }
if ($detectorActual -ne $detectorSha256) { throw "BlazeFace model checksum mismatch: $detectorActual" }

$customOpsPath = Join-Path $assetDir 'tflite_custom_ops.dll'
$sourcePath = Join-Path $vendorDir 'custom_ops\transpose_conv_bias.c'
$includePath = Join-Path $vendorDir 'custom_ops'
Push-Location $assetDir
try {
  & cl /nologo /O2 /LD /MT /Brepro /DTFLITE_USE_LOCAL_HEADERS "/I$includePath" $sourcePath "/link" "/OUT:$customOpsPath" /Brepro
  if ($LASTEXITCODE -ne 0) { throw "MediaPipe custom operator build failed ($LASTEXITCODE)" }
} finally {
  Pop-Location
}

foreach ($dll in @($runtimePath, $customOpsPath)) {
  $deps = (dumpbin /nologo /dependents $dll) -join "`n"
  Write-Host "Dependencies for $(Split-Path $dll -Leaf):`n$deps"
  if ($deps -match '(?i)vcruntime|msvcp|api-ms-win-crt|ucrtbase') {
    throw "$(Split-Path $dll -Leaf) unexpectedly depends on a VC++ runtime DLL"
  }
}

$customSha256 = (Get-FileHash $customOpsPath -Algorithm SHA256).Hash.ToLowerInvariant()
$manifest = @{
  source = 'google-ai-edge/flutter_litert'
  sourceCommit = $runtimeCommit
  customOpsSha256 = $customSha256
  runtimeSha256 = $runtimeSha256
  modelSha256 = $modelSha256
  detectorSha256 = $detectorSha256
} | ConvertTo-Json -Compress
[System.IO.File]::WriteAllText((Join-Path $assetDir 'manifest.json'), $manifest, [System.Text.Encoding]::ASCII)

function Compress-Asset([string] $Source, [string] $Destination) {
  $inputStream = [System.IO.File]::OpenRead($Source)
  $outputStream = [System.IO.File]::Create($Destination)
  try {
    $gzipStream = [System.IO.Compression.GZipStream]::new(
      $outputStream,
      [System.IO.Compression.CompressionLevel]::Optimal,
      $false
    )
    try { $inputStream.CopyTo($gzipStream) } finally { $gzipStream.Dispose() }
  } finally {
    $inputStream.Dispose()
    $outputStream.Dispose()
  }
}

Compress-Asset $runtimePath (Join-Path $assetDir 'libtensorflowlite_c-win.dll.gz')
Compress-Asset $customOpsPath (Join-Path $assetDir 'tflite_custom_ops.dll.gz')
Compress-Asset $modelPath (Join-Path $assetDir 'selfie_multiclass_256x256.tflite.gz')
Compress-Asset $detectorPath (Join-Path $assetDir 'blaze_face_short_range.tflite.gz')
Remove-Item $runtimePath, $customOpsPath, $modelPath, $detectorPath

Get-ChildItem $assetDir | Select-Object Name, Length
Write-Host "LiteRT SHA-256: $runtimeActual"
Write-Host "Segmenter SHA-256: $modelActual"
Write-Host "BlazeFace SHA-256: $detectorActual"
Write-Host "Custom operator SHA-256: $customSha256"
