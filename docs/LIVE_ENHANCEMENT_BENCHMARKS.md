# Live preview benchmarks (PE-5)

**Read this first.** Every figure here uses a **simulated camera** on a
**development laptop** (AMD Ryzen 7 PRO 7840U, 16 logical CPUs, Windows 11 x64).
Nothing was measured with a Canon body, a webcam, an Intel N100 or the WebView2
window. Hosted CI builds and tests the code but its timings are not recorded.

The client reading the stream is the test process itself, so CPU and memory
include reading the stream. "CPU" is percent of **one** core. "Age" runs from the
camera publishing a frame to it being ready to send.

## Before: the unprocessed preview

30 fps source, 8 s per row.

| Size | Frame | Go JPEG decode | Viewers | Delivered fps | Age p95 | CPU | Working set (peak) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 640×480 | 34 KB | not resolved by the clock | 1 | 30.0 | 0.9 ms | 2 % | 45 (70) MB |
| 640×480 | 34 KB | | 3 | 30.0 | 1.0 ms | 11 % | 46 (70) MB |
| 1280×720 | 68 KB | 6.1 ms | 1 | 30.0 | 1.1 ms | 3 % | 50 (80) MB |
| 1280×720 | 68 KB | | 3 | 30.0 | 1.4 ms | 14 % | 51 (80) MB |
| 1920×1080 | 127 KB | 12.6 ms | 1 | 30.0 | 1.3 ms | 5 % | 56 (105) MB |
| 1920×1080 | 127 KB | | 3 | 30.0 | 1.5 ms | 11 % | 58 (105) MB |

Still capture with a 150 ms simulated shutter: p50 150 ms, p95 151 ms. Frames
returned 102–104 ms after a replug, with the reconnect interval set to 100 ms
(2 s in the product).

## One frame

`go test ./internal/enhancement/live -bench .`

| Frame | Total | Decode | Resize | Colour | Encode |
| --- | --- | --- | --- | --- | --- |
| 480p | 10.8 ms | 2.5 | 0 | 4.3 | 4.0 |
| 720p | 32.9 ms | 7.3 | 0 | 13.2 | 12.4 |
| 1080p | 66.4 ms | 14.3 | 0 | 26.8 | 25.3 |
| 1080p shown at 720p | 44.6 ms | 14.2 | 7.2 | 12.0 | 11.2 |
| 1080p shown at 480p | 30.3 ms | 14.0 | 5.4 | 5.8 | 5.2 |

Preparing a new style takes about 10 ms, once.

## Enhanced stream

30 fps source, style ApexVoid Signature, two workers, 12 s per row.

| Camera | Setting | Viewers | Shown | fps | Process p95 | Age p95 | CPU | Working set (peak) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 640×480 | balanced | 1 | 640×480 | 24.0 | 13 ms | 13 ms | 25 % | 51 (71) MB |
| 640×480 | balanced | 3 | 640×480 | 24.0 | 12 ms | 12 ms | 28 % | 57 (76) MB |
| 1280×720 | balanced | 1 | 1280×720 | 24.0 | 32 ms | 32 ms | 66 % | 68 (89) MB |
| 1280×720 | balanced | 3 | 1280×720 | 23.9 | 51 ms | 51 ms | 92 % | 74 (102) MB |
| 1280×720 | performance | 1 | 853×480 | 24.0 | 29 ms | 29 ms | 60 % | 83 (111) MB |
| 1920×1080 | balanced | 1 | 1280×720 | 24.0 | 55 ms | 55 ms | 112 % | 104 (128) MB |
| 1920×1080 | balanced | 3 | 1280×720 | 24.0 | 50 ms | 50 ms | 110 % | 112 (128) MB |
| 1920×1080 | quality | 1 | 1920×1080 | 28.9 | 83 ms | 100 ms | 200 % | 107 (133) MB |
| 1920×1080 | performance | 1 | 853×480 | 24.0 | 30 ms | 30 ms | 67 % | 110 (136) MB |

No row fell back to raw. Still capture stayed at p50 150 ms, p95 151 ms. Frames
returned 108–157 ms after a replug on the same browser connection.

## Squeezed onto two CPU threads

The same run with the process restricted to two logical CPUs, so one worker, 20 s
per row. This checks that the controller steps down. It is **not** an N100
measurement: it is two threads of a much faster processor.

| Camera | Setting | Viewers | Ended at | fps | Process p95 | Age p95 | CPU |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 640×480 | balanced | 1 / 3 | balanced | 24.0 / 24.0 | 11 ms | 11 ms | 27–28 % |
| 1280×720 | balanced | 1 / 3 | balanced | 23.8 / 23.9 | 44 / 33 ms | 52 / 34 ms | 72–73 % |
| 1280×720 | performance | 1 | performance | 24.0 | 24 ms | 24 ms | 51 % |
| 1920×1080 | balanced | 1 | performance | 20.7 | 41 ms | 53 ms | 96 % |
| 1920×1080 | balanced | 3 | balanced | 22.6 | 48 ms | 80 ms | 101 % |
| 1920×1080 | quality | 1 | balanced | 21.1 | 62 ms | 90 ms | 100 % |
| 1920×1080 | performance | 1 | performance | 24.0 | 34 ms | 38 ms | 72 % |

The fps of a row that changed level includes the time before the change. A
1920×1080 camera costs about 20 ms per frame to decode and resize whatever is
shown, so one worker holds 720p at a little under 24 fps; the controller steps
down only below 75 % of the target.

## Targets

| Target (Windows x64, N100) | Development laptop | N100 |
| --- | --- | --- |
| 720p at 24 fps | 24.0 | not measured |
| Processing p95 under 100 ms | 32–51 ms | not measured |
| Added age preferably under 150 ms | 32–51 ms to ready-to-send | not measured |
| At most one frame waiting | by construction, tested | same code |
| No slower capture | unchanged (simulated shutter) | not measured with a camera |
| Stable memory | no growth in 30 min or 100 sessions | not measured |
| Automatic raw fallback | tested | not measured |

## With facial analysis on (PE-5.2)

The facial analysis is measured separately, with real models and licensed portraits in front of the simulated camera:
[LIVE_FACE_TRACKING_BENCHMARKS.md](LIVE_FACE_TRACKING_BENCHMARKS.md). In short, on this laptop the preview keeps 24 fps, the analysis adds
3–13 ms to the median frame age and about 1.3–1.5 cores, capture is unchanged, and on two CPUs the analysis is the first thing given up.
The figures on this page are for the colour preview alone and were re-measured from the unmodified PE-5.1 code before PE-5.2 began.

## Endurance

Same laptop, Windows, simulated 1280×720 camera at 30 fps, balanced quality.

### 30 minutes of continuous preview

The style was switched between Golden Film and Noir Glam every 10 s, with one
viewer. Sampled each minute from minute 1 to 29.

| Measure | Result |
| --- | --- |
| Delivered frame rate | 23.89–23.96 fps in every sample |
| Processing and age p95 | 31–42 ms, no upward trend |
| Level changes, errors, raw fallbacks | none |
| Finished too late and discarded | 145 frames by minute 29 (about 0.3 %) |
| Style changes | 177; the slowest appeared after 150 ms |
| Frames delivered | 43,056 |
| Goroutines | 19 throughout |
| Go heap after collection | 6.3–9.2 MB |
| Working set | 59–64 MB (peak 74 MB) |
| CPU | 73–82 % of one core |

### 100 booth sessions

Each session: enter Booth, pick a look, shoot, compose, leave Booth. The camera
was unplugged every 10th session, three extra viewers joined every 5th, and the
live preview was switched off and on every 3rd.

| Measure | Result |
| --- | --- |
| Duration | 4 min 36 s |
| Replugs, extra viewers, off/on cycles | 10, 60, 33 |
| Recovery failures, preview errors, raw fallbacks | 0, 0, 0 |
| Goroutines | 19 after every 20th session; 9 once the viewer closed |
| Go heap after collection | 7.9–8.0 MB during, 3.5 MB after |
| Working set during sessions | 268–442 MB, peak 528 MB |
| Working set after | 221 MB |

The peak did not grow after the first 20 sessions (524 to 528 MB). The sessions
also compose 2400×1600 originals, and this run does not separate that memory from
the preview's; the preview-only run above stayed at 59–64 MB. The working set
remaining high while the heap returned to 3.5 MB is consistent with freed memory
not yet handed back to Windows; that was not investigated further.

## Repeating the measurements

```sh
go test ./internal/enhancement/live -run '^$' -bench . -benchtime 3s
LIVE_BENCH=1 LIVE_BENCH_WINDOW=12s go test ./internal/app -run 'LivePreview(Baseline|Enhanced)' -v
LIVE_ENDURANCE=1 LIVE_ENDURANCE_STREAM=30m LIVE_ENDURANCE_SESSIONS=100 \
  go test ./internal/app -run LiveEndurance -v -timeout 90m
```
