#!/usr/bin/env bash
# Build locally from the vaulted Canon DLLs; never embed a vault password.
set -euo pipefail
if [ "$#" -ne 2 ]; then
  echo "Usage: $0 /path/to/ansible-library /path/to/vault-password-file" >&2
  exit 2
fi
repo_root=$(cd "$(dirname "$0")/.." && pwd)
ansible_root=$(cd "$1" && pwd)
password_file=$2
case "$password_file" in /*) ;; *) password_file="$(pwd)/$password_file" ;; esac
cd "$repo_root"
sdk_dir=internal/camera/edsdk/embedded
output_dir=${OUTPUT_DIR:-dist}
if [ -e "$sdk_dir" ]; then echo "Refusing to overwrite $sdk_dir" >&2; exit 1; fi
trap 'rm -rf "$sdk_dir"' EXIT
mkdir -p "$sdk_dir" "$output_dir"
for dll in EDSDK.dll EdsImage.dll; do
  ansible-vault decrypt --vault-password-file "$password_file" --output "$sdk_dir/$dll" "$ansible_root/roles/canon_edsdk/files/$dll.vault"
done
printf '%s  %s\n' \
  2504ecdad15dbd4c141de3c43ea8c4e1b38d34e462a81b2d1b16b69cbbb11c98 "$sdk_dir/EDSDK.dll" \
  714a226306bdcda32639c4ca97957c4ef390f1c61e3aac20cc5f61b992ebeb40 "$sdk_dir/EdsImage.dll" | sha256sum -c -
if [ ! -f cmd/photobooth/frontend_dist/index.html ]; then echo 'Build the frontend first (cd frontend && npm ci && npm run build).' >&2; exit 1; fi
# production turns off WebView developer tools (see docs/BOOTH_SECURITY.md)
tags=production,embedcanon
vision_assets=internal/enhancement/vision/assets
if [ -f "$vision_assets/libtensorflowlite_c-win.dll.gz" ] && \
   [ -f "$vision_assets/tflite_custom_ops.dll.gz" ] && \
   [ -f "$vision_assets/selfie_multiclass_256x256.tflite.gz" ] && \
   [ -f "$vision_assets/manifest.json" ]; then
  tags="$tags,embedvision"
elif [ "${REQUIRE_EMBEDDED_VISION:-0}" = 1 ]; then
  echo 'The pinned PE-2 runtime assets must be staged for this portable build.' >&2
  exit 1
else
  echo 'Note: PE-2 runtime assets are not staged; local builds will report skin analysis unavailable.' >&2
fi
if [ -f internal/video/embedded/ffmpeg.exe.gz ] && [ -f internal/video/embedded/FFMPEG-LICENSE.txt ]; then
  tags="$tags,embedffmpeg"
elif [ "${REQUIRE_EMBEDDED_FFMPEG:-0}" = 1 ]; then
  echo 'FFmpeg must be staged for the single-file CI build.' >&2
  exit 1
else
  echo 'Note: FFmpeg is not staged; video requires a separate FFmpeg installation.' >&2
fi
version=${APP_VERSION:-0.4.0-dev}
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags "$tags" -ldflags "-H windowsgui -s -w -X main.version=$version" -o "$output_dir/ApexVoidPhotobooth-canon.exe" ./cmd/photobooth
printf 'Built %s/ApexVoidPhotobooth-canon.exe\n' "$output_dir"
