# Guest choice of look (PE-4)

Booth guests can pick how their photos will look, see that look on the photos they choose from, approve the finished
composition and get exactly what they approved. It is **off by default**: until an operator turns it on, Booth Mode
behaves as before.

PE-4 adds no processing of its own. A "look" is a colour style (PE-1) at a set intensity plus a skin profile (PE-2),
rendered by the same engine and the same code path as the print.

## Operator setup

Studio → Settings → Photo enhancement → **Guest choice in Booth**.

![Operator policy](img/pe4/operator-guest-policy.png)

| Setting | Meaning |
|---|---|
| Guest choice | **Operator only** (default): no choice. **Choose before shooting**: fixed for the session. **Choose, may change before confirming**: the guest can switch look during review |
| Looks guests can pick | Up to 12, in display order: optional name, colour style, intensity, skin profile (off, natural, soft, studio) |
| Offer "Original" | Adds a look with no processing |
| Preselected look | Selected when the guest arrives |
| Show the vibe on the photos | The selection grid shows each photo with the look |
| Require previews | If on, a guest cannot save without seeing the final preview. If off, a failed preview can be skipped |
| Sample picture for the cards | A built-in illustration, or a portrait the operator imports |

Studio sessions always use the operator's own style. In Booth sessions with guest choice, the guest's look replaces it.
If no look other than Original can be offered, the booth behaves as "Operator only".

### The sample picture

Look cards never show a customer's photo. They show one picture: the built-in illustration, or a portrait the operator
imported. The imported file is reduced to at most 1280 px and re-encoded, which removes camera metadata, and stored at
`<library>/enhancement/guest-sample.jpg`.

The illustration shows colour styles well but has no skin texture, so a skin-only look looks the same as Original on it.
Import a portrait of someone who agreed to be shown if the booth offers skin profiles.

## Guest flow

Frame → **Choose your vibe** → shoot → pick favourites → **Your picture** (final preview) → confirm → result.

![Vibe selector](img/pe4/vibe-landscape.png)
![Photo choice with the look applied](img/pe4/pick-with-look-1280x720-150pct.png)
![Final preview](img/pe4/final-preview.png)

Guests see look names and a short description. They never see sliders, intensities or other adjustment values.

## The look on the camera preview

With the [live preview](PE5_LIVE_ENHANCEMENT.md) on, the camera preview shows the colour part of the guest's look from the
photo screen on: through the countdown, capture and review. Skin enhancement and film grain appear on the photos, not on
the preview. The pick shown before a session is kept in memory only, changes no setting and is forgotten when the session
ends.

![Booth countdown with the picked look](img/pe5/guest-countdown-portrait.png)

## What a session freezes

When shooting starts, every allowed look is written into the session's enhancement snapshot with its complete recipe,
together with the mode and the chosen look. Changing the settings, or deleting a style, during a session does not change
it. The snapshot's top-level fields remain the effective recipe, so the render path needs to know nothing about guests.

The block is stored as `guest` inside the existing snapshot (schema 3). There is no database migration, and an older
build reading the library ignores it. `enhancement.ProcessingVersion` is unchanged.

Each change of look increases a revision. Requests made for an older revision are refused, so a late response cannot
put the wrong look on screen.

## Preview and approval

`GenerateCompositionPreview` renders the real composition at print size, in memory. It selects, discards and saves
nothing. `ConfirmComposition` stores **those bytes** as the session's composition, after checking that the photos, their
order and the frame are still the ones shown. Printing uses the stored image. Originals are never modified.

The preview reports what the picture really contains: the look as chosen, colour only (skin enhancement could not run),
no face found, original, or unprocessed. The final screen says so.

## When skin enhancement is unavailable

- Before a session: a skin-only look is not offered; a combined look is offered as colour only and says so.
- During a session: the composition is made with colour only, and the preview says so.
- A photo with no face gets the colour style without skin smoothing.

## Isolation and privacy

- Every guest call is answered only for the session on screen (shooting, review or saving) and only within the policy
  frozen for it. An earlier session's photos cannot be requested.
- `/guest/card`, `/guest/photo` and `/guest/composition` require the per-run media token, send `Cache-Control: no-store`,
  and answer 403 outside the session or policy and 409 for an outdated revision or preview.
- When a session is left, its in-memory thumbnails, decoded photos, face analysis and pending preview are discarded and
  background rendering is cancelled.
- No face landmarks, masks or identity information are persisted. Nothing is uploaded.

While Booth Mode is on, the backend also refuses operator methods and routes: guests cannot change this policy, open
the library or call Studio previews. What that covers, and what it does not, is in
[BOOTH_SECURITY.md](BOOTH_SECURITY.md).

## Performance

Thumbnails are prepared by one background worker that never blocks capture. If it is behind, the screen's own request
renders the same picture. Measurements are in [ENHANCEMENT_BENCHMARKS.md](ENHANCEMENT_BENCHMARKS.md).

## Tests

- `internal/app/guest_test.go`: policy, direct-call refusal, session isolation, approved-bytes equality, fallbacks.
- `internal/app/guest_journeys_windows_test.go` (Windows, `-tags embedvision`): ten journeys with the bundled models,
  licensed portraits through a fixture camera and a fake printer, plus timings.
- `frontend/src/features/booth/guest/guestChoice.test.tsx`: booth screens.

Screenshots in `img/pe4/` come from `cmd/uxharness` (the real backend and frontend with a simulated camera) in a headless
browser, **not** from the Wails desktop window. Acceptance on booth hardware is listed in
[HARDWARE_TESTS.md](HARDWARE_TESTS.md) section J and has not been performed.

## Not included

- Booth Mode has only a dark theme; PE-4 did not add a light one.
- No face photograph is bundled for the look cards.
- Looks combine existing styles and skin profiles; there is no custom skin profile editor.
