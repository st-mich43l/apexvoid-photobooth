# PE-3.1: Enhancement Studio (architecture, not implemented)

This is a design for the next step. PE-3.0 deliberately builds only the
foundations it needs (a pinned source model and one shared pipeline). The studio
itself is not built, and nothing here is a commitment on scope or timing.

## Purpose

Let an operator tune the look (colour style plus beauty) against a real photo,
compare it with the original, and save it as the booth's setting, with what they
see matching what prints.

## What PE-3.0 already provides

| Piece | Where | What it gives the studio |
| --- | --- | --- |
| Fixed preview source | `ResolveEnhancementSource`, `ListEnhancementSources` (`internal/app/enhance_source.go`) | A source is `sample` or one media ID. `latest` is resolved once, so the photo under the sliders never changes by itself. |
| Content identity | SHA-256 of the edited bytes | Re-editing a photo invalidates its previews; an unchanged photo never re-analyses. |
| One analysis | canonical image ≤ 1280 px, shared by every preview width and print | Slider drags reuse face geometry and the mask. |
| One effective config | `effectiveSnapshot` / `SnapshotWithBeauty` | The studio's "After" is built by the same code path as a print snapshot. |
| Typed preview errors | 400 / 404 / 503 / 504 / 500 | The studio can say why a preview failed. |
| One image lifecycle | `useImageLifecycle` | Loading, retry, timeout and stale-response rejection are not re-implemented. |
| Independent controls | colour and beauty state are independent in every combination | Any combination can be compared. |

## Components

```
Settings ▸ Enhancement Studio
├─ SourcePicker        recent photos + "sample"; shows the fixed source ID in use
├─ ComparisonStage     Before | After, split slider or side by side, zoom + pan synced
├─ StyleControls       colour style, intensity (existing PE-1 controls)
├─ BeautyControls      profile, sliders (existing PE-2 controls, debounced)
├─ AnalysisInspector   optional overlay: face boxes, skin mask, protection (diagnostic)
├─ StatusBar           runtime state, "applied" status from real render metadata
└─ SaveBar             apply to booth, revert, reset to preset
```

`ComparisonStage` renders two `PreviewImage`s that share one `useImageLifecycle`
implementation. Before is always the unenhanced photo.

## Data flow

1. `SourcePicker` calls `ListEnhancementSources(limit)` and holds a fixed
   `EnhancementSource.ID`. Choosing "newest" resolves to an ID once and shows it.
2. Controls produce a draft `{colour, beauty}` that is local to the studio. Nothing
   is written to settings until Save.
3. The stage requests `/enhance/preview?src=<id>&preset=…&intensity=…&w=<width>` (beauty parameters as today). The server
   renders through `effectiveSnapshot` using the cached canonical analysis.
4. The response headers/metadata report what was actually applied (profile, faces
   found, fallback). The status bar shows that, not the requested values.
5. Save writes `settings.enhancement` once through the field-wise patch. New
   sessions snapshot it as they do today; existing snapshots are untouched.

## API additions (small)

- Source listing needs nothing new: `listEnhancementSources` and
  `resolveEnhancementSource` are already bound in `frontend/src/shared/api.ts`.
- `GET /enhance/analysis?src=` → face boxes and mask summary for the inspector
  (read-only, from the cached analysis; new).
- Preview responses add an `X-Enhance-Applied` summary (new). The existing
  `AppliedStyle` logic is the model.

No new write endpoints. Whether the applied summary is a header or a JSON side-call is an open design choice.

## Caching and performance

- Analysis once per content identity (64 MiB LRU, existing).
- Rendered previews per `(identity, config hash, width)` (48 MB LRU, existing).
- While a slider is dragging: render at 480 px or 960 px; on release, render the
  larger size. PE-3.0 measured 4 to 112 ms for those widths on a development PC
  with a warm analysis; that has not been measured on the booth hardware.
- Cancel the in-flight request on every new input (the request context already
  cancels the render). Ignore any response whose request key is stale.
- The first request for a photo pays the analysis (about 0.6 to 1.2 s on the
  development PC). The studio should show "analysing" separately from "rendering".

## State model

- Draft (studio-local), Saved (settings), Applied (from render metadata) are three
  different things and are shown as such. A dirty indicator compares Draft with
  Saved.
- The runtime unavailable state is shown, offers "check again", and always allows
  Beauty Off. Colour grading keeps working.

## Testing plan

- Reuse the PE-3.0 combination matrix (seven colour/beauty combinations) against
  the studio's request builder.
- A request-ordering test: out-of-order responses never replace a newer one.
- Dirty/Saved/Applied transitions; Save writes one patch; Revert restores Saved.
- Accessibility: keyboard-operable split slider, labelled controls, reduced motion.
- Visual: the evidence harness already produces four-panel comparisons; a golden
  comparison against the saved look would catch preview/print drift.

## Risks

- Preview/print drift is the main risk. Keep a single config builder and add a
  test that renders the same photo through the preview path and the print path and
  compares pixels at equal size.
- A slow runtime on the target hardware may make live sliders feel laggy; measure
  on the N100 before committing to live preview rather than apply-on-release.
- Large mask overlays are diagnostic only; do not ship them to guests.

## Explicitly out of scope for PE-3.1's first cut

Per-face adjustment, manual mask painting, new models, new inference engines,
guest-facing style selection, and any change to the pinned `pe2.4` pixel
algorithm.
