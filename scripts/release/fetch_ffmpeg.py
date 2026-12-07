#!/usr/bin/env python3
"""Fetch the pinned FFmpeg build, verify it and prepare it for embedding.

Used by every Windows build path. The pin is ffmpeg.json next to this file.

- the archive is taken from a local cache when its checksum already matches
- each URL is tried a bounded number of times for transient failures; a missing
  file (404/410) moves on to the next URL at once
- a complete download with the wrong checksum stops the build: it is never
  replaced by another source
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import shutil
import sys
import time
import urllib.error
import urllib.request
import zipfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ATTEMPTS = 4
BACKOFF_SECONDS = (2, 5, 12)
RECOVERY = "See 'FFmpeg provenance and recovery' in docs/THIRD-PARTY.md."


class FetchError(Exception):
    pass


class ChecksumMismatch(FetchError):
    pass


def load_pin(path: Path = HERE / "ffmpeg.json") -> dict:
    pin = json.loads(path.read_text(encoding="utf-8"))
    for key in ("build", "sha256", "size", "urls", "releasePage", "sourceCommit"):
        if not pin.get(key):
            raise FetchError(f"{path.name}: {key} is missing")
    if any("/latest/" in u or u.endswith("/latest") for u in pin["urls"]):
        raise FetchError(f"{path.name}: a moving 'latest' URL cannot be pinned")
    return pin


def sha256_of(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def _download(url: str, dest: Path, opener) -> None:
    with opener(url, timeout=120) as response, open(dest, "wb") as out:
        shutil.copyfileobj(response, out, 1 << 20)


def fetch(pin: dict, cache: Path, opener=urllib.request.urlopen, sleep=time.sleep, log=print) -> Path:
    cache.mkdir(parents=True, exist_ok=True)
    target = cache / f"{pin['build']}.zip"
    if target.is_file() and sha256_of(target) == pin["sha256"]:
        log(f"FFmpeg: using the verified cached archive {target.name}")
        return target
    partial = target.with_suffix(".part")
    failures = []
    for url in pin["urls"]:
        for attempt in range(1, ATTEMPTS + 1):
            try:
                _download(url, partial, opener)
                size = partial.stat().st_size
                if size < pin["size"]:
                    raise OSError(f"truncated download ({size} of {pin['size']} bytes)")
                actual = sha256_of(partial)
                if actual != pin["sha256"]:
                    partial.unlink()
                    raise ChecksumMismatch(f"checksum mismatch for {url}: expected {pin['sha256']}, got {actual}. {RECOVERY}")
                partial.replace(target)
                log(f"FFmpeg: downloaded and verified {url}")
                return target
            except urllib.error.HTTPError as e:
                failures.append(f"{url}: HTTP {e.code}")
                if e.code in (404, 410):
                    break
            except (urllib.error.URLError, OSError) as e:
                failures.append(f"{url}: {e}")
            if attempt < ATTEMPTS:
                sleep(BACKOFF_SECONDS[min(attempt, len(BACKOFF_SECONDS)) - 1])
    partial.unlink(missing_ok=True)
    raise FetchError("FFmpeg could not be downloaded:\n  " + "\n  ".join(failures) + f"\n{RECOVERY}")


def prepare(pin: dict, archive: Path, out: Path) -> None:
    """Write ffmpeg.exe.gz and FFMPEG-LICENSE.txt, the two files go:embed needs."""
    out.mkdir(parents=True, exist_ok=True)
    prefix = pin["build"] + "/"
    with zipfile.ZipFile(archive) as z:
        # mtime=0 keeps the embedded bytes identical from one build to the next
        with z.open(prefix + "bin/ffmpeg.exe") as src, open(out / "ffmpeg.exe.gz", "wb") as raw:
            with gzip.GzipFile(filename="", mode="wb", fileobj=raw, compresslevel=9, mtime=0) as dst:
                shutil.copyfileobj(src, dst, 1 << 20)
        with z.open(prefix + "LICENSE.txt") as src, open(out / "FFMPEG-LICENSE.txt", "wb") as dst:
            shutil.copyfileobj(src, dst)


def main(argv: list[str] | None = None) -> int:
    root = HERE.parents[1]
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--cache", type=Path, default=root / ".ffmpeg-cache")
    parser.add_argument("--out", type=Path, default=root / "internal/video/embedded")
    args = parser.parse_args(argv)
    try:
        pin = load_pin()
        prepare(pin, fetch(pin, args.cache), args.out)
    except (FetchError, KeyError, zipfile.BadZipFile) as e:
        print(f"error: {e}", file=sys.stderr)
        return 1
    for name in ("ffmpeg.exe.gz", "FFMPEG-LICENSE.txt"):
        print(f"{args.out / name}: {(args.out / name).stat().st_size} bytes")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
