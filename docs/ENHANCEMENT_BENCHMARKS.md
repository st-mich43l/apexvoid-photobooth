# Enhancement benchmarks

These are measurements of the [photo enhancement](PHOTO_ENHANCEMENT.md) engine (PE-1). **They are not
target-hardware results.** The booth's intended hardware is an Intel N100-class mini PC (4 cores / 4 threads, 8–16
GB RAM), and nothing below was measured on one.

## Test machine

| | |
| --- | --- |
| CPU | AMD Ryzen 7 PRO 7840U (8 cores / 16 threads, laptop part) |
| OS | Linux under WSL2 (kernel 6.18) |
| Go | 1.27.1, `GOARCH=amd64` |
| Run as | `GOMAXPROCS=4` (see below) |

`GOMAXPROCS=4` matches the core count of an N100. It is not an N100 emulation: each 7840U core is considerably faster
(higher clocks, wider cores, bigger caches). Our rough expectation, **not a measurement**, is that an N100 is about
1.5–2.5× slower per core on this kind of code. The application uses `min(CPUs, 4)` engine workers per image and two
images at a time.

## Engine: grading one decoded JPEG

`go test ./internal/enhancement -run '^$' -bench 'BenchmarkProcess|BenchmarkBypass' -benchtime 5x`

The input is a decoded JPEG (YCbCr, as the library delivers it). The recipe is a deliberately heavy one: every
stage, a 33³ LUT and grain. That is more than any built-in style uses.

| Image | Resolution | 1 worker | 4 workers | Allocated / op | Allocs / op |
| --- | --- | --- | --- | --- | --- |
| Thumbnail | 640 × 480 | 34 ms | **9.9 ms** | 1.3 MB | 39–46 |
| Preview | 1920 × 1080 | 226 ms | **64 ms** | 8.4 MB | 41–51 |
| High-resolution | 4000 × 3000 | 1.37 s | **394 ms** | 48 MB | 36–47 |
| Canon R100 class | 6000 × 4000 | 2.73 s | **764 ms** | 96 MB | 38–51 |
| Original mode (bypass) | 6000 × 4000 | — | **243 ns** | 0 B | 0 |

- Cost is about 110 ns per pixel per core and scales almost linearly with workers.
- Allocation is essentially the output image (4 bytes per pixel) plus small tables. No per-pixel allocation; the
  allocation count stays roughly constant across sizes.
- Original mode does no pixel work and allocates nothing.

## What a guest actually waits for: one composed frame

`go test ./internal/app -run '^$' -bench 'BenchmarkFinalizeComposition/<case>' -benchtime 4x`, one case per process
so the peak-memory figure belongs to that case.

The work is a 4-photo 4×6 sheet from four 6000 × 4000 JPEGs: decode each photo (one at a time, as finalize does),
optionally reduce and grade it, then compose and encode the frame.

| 4 × 6 sheet | Enhancement off (unchanged path) | Studio Clean | Golden Film (LUT + grain) |
| --- | --- | --- | --- |
| 300 dpi: time | 1.70 s | **0.97 s** | **1.03 s** |
| 300 dpi: peak RSS | 475 MB | **203 MB** | **202 MB** |
| 600 dpi: time | 2.30 s | — | **2.59 s** |
| 600 dpi: peak RSS | 896 MB | — | **444 MB** |

The enhanced path is **faster and uses less memory** than the unchanged path at 300 dpi:

- Each photo is first reduced to roughly what its frame window needs, with an integer box filter that reads each
  source pixel once. The disabled path keeps its original behaviour: the compositor resamples each full 24 MP photo
  into its window.
- Grading then runs on about 1–4 MP instead of 24 MP.
- Only one full-resolution decode is alive at a time.

At 600 dpi the windows need more pixels, so the reduction is smaller and enhancement adds about 0.3 s per frame.

> The first implementation reduced photos with a CatmullRom resample of the whole image and **added** about 1.35 s
> per frame at 300 dpi. That measurement is why the box pre-reduction exists.

## Previews

`go test ./internal/app -run '^$' -bench BenchmarkEnhancementPreview`

| Case | Time | Allocated |
| --- | --- | --- |
| 640 px preview, not cached (includes generating the sample scene and JPEG encoding) | 31 ms | 3.6 MB |
| 640 px preview, cached | **6.6 µs** | 3 KB |

A test also asserts that a cached preview through the loopback HTTP server returns in under 150 ms.

## Against the PE-1 targets

| Target | Measured here | Status on N100-class hardware |
| --- | --- | --- |
| Cached preview < 150 ms | 6.6 µs (in process); < 150 ms over HTTP (asserted by a test) | Expected to hold with a wide margin; not measured |
| Thumbnail processing < 500 ms | 9.9 ms (640 × 480, 4 workers) | Expected to hold; not measured |
| Full-resolution grading ≈ 1 s per photo | 0.76 s per 24 MP photo (4 workers) | **Unverified.** At an estimated 1.5–2.5× slower per core this would be about 1.1–1.9 s per full-resolution photo. Finalize never grades at full resolution, though; the whole 4-photo frame above took 1.0 s. |
| Stable memory over repeated sessions | Goroutine count stable over 5 enhanced sessions (test); peak RSS is lower with enhancement | Long-run RSS on Windows not measured |

## Guest choice (PE-4)

Measured on Windows 11 Pro on the same Ryzen 7 PRO 7840U (16 threads, 31 GB, not limited to 4), with the bundled LiteRT
models, licensed portraits through a fixture camera and a fake printer, on an otherwise idle machine. **Not measured on
an N100**, with a real camera or with a real printer.

| Operation | Samples | p50 | p95 | Target | Here |
| --- | ---: | ---: | ---: | --- | --- |
| Look card, first render | 5 | 67 ms | 1103 ms | | the p95 is the first call, which loads the models |
| Look card, cached | 5 | 36 ms | 38 ms | < 150 ms | met |
| Thumbnail, new photo | 40 | 704 ms | 1469 ms | < 1 s per photo | **p50 met, p95 missed** |
| Thumbnail, cached | 40 | < 1 ms | 1 ms | < 150 ms | met |
| Thumbnail after changing look | 40 | 54 ms | 70 ms | < 500 ms | met |
| 4-photo composition preview | 5 | 1.35 s | 1.54 s | < 8 s | met |
| 8-shot sequence, thumbnails off | 3 | 6.83 s | 6.90 s | | |
| 8-shot sequence, thumbnails on | 3 | 6.94 s | 7.00 s | no capture regression | about 0.1 s over the sequence |

Five consecutive sessions took 73.1 s of wall time and 76.9 s of process CPU; the peak working set was 636 MB (633 MB
before them). Cache hit rate is not instrumented, and cancellation latency was not timed.

```sh
PE2_PORTRAIT_FIXTURE_DIR=<fixtures> go test -count=1 -v -tags embedvision ./internal/app -run '^TestGuestPerformance$'
```

CI runs the same test on its Windows runner and puts the numbers in the job summary.

## Enhancement Studio (PE-3.1)

One run of `TestLicensedPortraitStudio` with the bundled models on a development PC (AMD Ryzen 7 PRO 7840U, 16
threads) on four licensed portraits of 2 to 13 MP. **Not an N100 measurement.**

| Step | n | p50 | p95 |
| --- | --- | --- | --- |
| First preview of a photo, including analysis (1280 px) | 4 | 1.11 s | 1.30 s |
| While a slider is dragged (480 px, analysis cached) | 32 | 57 ms | 68 ms |
| After release (1280 px) | 32 | 99 ms | 132 ms |
| Full resolution | 4 | 1.08 s | 2.20 s |

The runtime started in 215 ms. A full-resolution render that was replaced returned 306 ms after the newer request,
which itself took 41 ms. The test process reserved at most 527 MB of heap. Windows CI repeats the run and writes the
lines to its job summary.

PE-3.0's slowest full-resolution case (5 s, a 24 MP photo) was the single-threaded skin pass. On the same PC under
WSL, a 24 MP benchmark of that pass went from 4.18 s to 1.23 s with identical pixels. UI responsiveness on the booth
machine has not been measured.

## How to reproduce

```sh
GOMAXPROCS=4 go test ./internal/enhancement -run '^$' -bench 'BenchmarkProcess|BenchmarkBypass' -benchtime 5x
for c in '4x6@300dpi/off$' '4x6@300dpi/golden-film' '4x6@600dpi/off$' '4x6@600dpi/golden-film'; do
  GOMAXPROCS=4 go test ./internal/app -run '^$' -bench "BenchmarkFinalizeComposition/$c" -benchtime 4x
done
go test ./internal/app -run '^$' -bench BenchmarkEnhancementPreview
```

`peakRSS_MB` is read from `/proc/self/status` (`VmHWM`), so it is only reported on Linux.

On the booth PC, run the same commands to replace the estimates above with measurements. The Windows CI job runs the
tests, not these benchmarks.
