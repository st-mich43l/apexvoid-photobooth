import { translate } from "../../../shared/i18n";
import type { ShootingArea } from "../../../shared/types";
import { LivePreview } from "../../../shared/ui";
import { rectStyle, sameShape, turnedStyle } from "../captureGeometry";

/**
 * The live picture, whole and never stretched, with the shooting area marked on it and everything outside darkened. The
 * overlay is screen furniture: nothing of it is part of a photograph. The same element tree is kept in every state, so
 * the stream is not reopened between preview, countdown and capture.
 */
export function ShotStage({ area, streamAspect, onAspect, language }:
  { area?: ShootingArea; /** width / height of the frames the stream is delivering, once known */ streamAspect: number; onAspect: (aspect: number) => void; language?: string }) {
  const rotate = area?.camera.rotate ?? 0;
  const quarter = rotate === 90 || rotate === 270;
  const aspect = streamAspect > 0 ? (quarter ? 1 / streamAspect : streamAspect) : area?.liveAspect ?? 0;
  // an area computed for a differently shaped picture would be drawn in the wrong place: wait for the new one
  const guide = area?.guide && sameShape(area.liveAspect, aspect) ? area.guide : undefined;
  return (
    <div className={`g-shot ${aspect > 0 ? "shaped" : ""}`} style={aspect > 0 ? { ["--shot-ar" as string]: aspect } : undefined}>
      <LivePreview styled className="g-live" mediaStyle={aspect > 0 ? turnedStyle(rotate, aspect, !!area?.camera.mirrored) : undefined} onAspect={onAspect} />
      {guide && <div className="g-shot-target" style={rectStyle(guide.rect)} data-guide={area!.area.mode} role="img" aria-label={translate(language, "framingGuide")} />}
    </div>
  );
}
