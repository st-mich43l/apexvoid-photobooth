# Writes ATTRIBUTION.md for the PE-3.0 evidence artifact from the evaluation
# manifest, so every derivative image is credited and licensed correctly.
param([Parameter(Mandatory)][string]$Evidence)
$ErrorActionPreference = 'Stop'

$manifest = Get-Content (Join-Path $PSScriptRoot '..\internal\enhancement\vision\testdata\eval-manifest.json') -Raw | ConvertFrom-Json
$lines = @(
  '# PE-3.0 evaluation evidence',
  '',
  'These images are generated derivatives of public Wikimedia Commons photographs, for internal engineering review only. Derivatives of CC BY-SA photographs are shared under the same CC BY-SA licence.',
  '',
  'Panels are Original (top-left), Natural (top-right), Soft (bottom-left), Studio (bottom-right). Mask overlays show the inferred skin alpha in magenta; detector overlays show face boxes and landmarks.',
  '',
  'This is a small single-annotator evaluation set. It does not establish demographic coverage, professional photo quality or physical print quality.',
  ''
)
foreach ($image in $manifest.images) {
  $lines += "- $($image.title) - $($image.author), $($image.license). Source: $($image.pageUrl)"
}
Set-Content -Path (Join-Path $Evidence 'ATTRIBUTION.md') -Value $lines -Encoding utf8
