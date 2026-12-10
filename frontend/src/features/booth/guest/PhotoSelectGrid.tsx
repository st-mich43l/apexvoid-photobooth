import { useState, type ReactNode } from "react";
import { formatTranslation, translate } from "../../../shared/i18n";
import { Icon } from "../../../shared/icons";
import { MediaImage } from "../../../shared/MediaImage";
import type { NormRect, Shot } from "../../../shared/types";
import { rectStyle, sameShape } from "../captureGeometry";
import { selectGridShape, type PhotoSelection } from "../photoSelection";

/**
 * Every captured photograph, each one a single large touch target: tap to select, tap again to unselect. A selected photo
 * shows a clear border and its number in the selection (1 = first in the frame). The tile takes the photograph's real
 * aspect ratio, so the whole photograph stays visible; what the frame will cut off is darkened: for a chosen photo, by the
 * window it was chosen for; otherwise by the area every window keeps.
 * No camera call is made from here.
 */
export function PhotoSelectGrid({ candidates, selection, mediaUrl, language, disabled, renderExtra, onImageStatus, lookUrl, lookFallback, crop, cropShape }:
  { candidates: readonly Shot[]; selection: PhotoSelection; mediaUrl: (id: string, kind: "preview" | "thumb") => string; language?: string; disabled?: boolean; renderExtra?: (shot: Shot) => ReactNode; onImageStatus?: (id: string, ready: boolean) => void;
    /** Guest sessions: the photo with the chosen look. */ lookUrl?: (id: string) => string;
    /** When true, a photo whose look preview fails is shown as taken, and says so. */ lookFallback?: boolean;
    /** What stays visible of a photo chosen at position `order` (0 = not chosen), and the photo shape that was computed for. */
    crop?: (order: number) => NormRect | undefined; cropShape?: number }) {
  const ordered = [...candidates].sort((a, b) => a.slot - b.slot);
  const landscape = selectGridShape(ordered.length, false), portrait = selectGridShape(ordered.length, true);
  const vars = { ["--cl" as string]: landscape.cols, ["--rl" as string]: landscape.rows, ["--cp" as string]: portrait.cols, ["--rp" as string]: portrait.rows };
  return (
    <div className="g-pick-grid" style={vars} data-count={ordered.length}>
      {ordered.map((shot) => <PickTile key={shot.mediaId} shot={shot} src={lookUrl ? lookUrl(shot.mediaId) : mediaUrl(shot.mediaId, "thumb")} fallback={lookUrl && lookFallback ? mediaUrl(shot.mediaId, "thumb") : undefined} order={selection.orderOf(shot.mediaId)} language={language}
        disabled={!!disabled} onToggle={() => selection.toggle(shot.mediaId)} onImageStatus={onImageStatus} extra={renderExtra?.(shot)}
        crop={crop?.(selection.orderOf(shot.mediaId))} cropShape={cropShape ?? 0} />)}
    </div>
  );
}

function PickTile({ shot, src, fallback, order, language, disabled, onToggle, onImageStatus, extra, crop, cropShape }: { shot: Shot; src: string; fallback?: string; order: number; language?: string; disabled: boolean; onToggle: () => void; onImageStatus?: (id: string, ready: boolean) => void; extra?: ReactNode; crop?: NormRect; cropShape: number }) {
  const [ar, setAr] = useState(1.5);
  const [failedSrc, setFailedSrc] = useState("");
  const plain = !!fallback && failedSrc === src;
  const shown = plain ? fallback : src;
  const status = (ready: boolean) => {
    if (!ready && fallback && !plain) { setFailedSrc(src); return; }
    onImageStatus?.(shot.mediaId, ready);
  };
  const selected = order > 0;
  const label = selected ? formatTranslation(language, "photoSelectedAria", { number: shot.slot + 1, order }) : formatTranslation(language, "photoUnselectedAria", { number: shot.slot + 1 });
  return (
    <div className={`g-pick ${selected ? "on" : ""}`}>
      <button type="button" className="g-pick-tile" aria-pressed={selected} aria-label={label} disabled={disabled} onClick={onToggle} data-slot={shot.slot}>
        <span className="g-pick-img" style={{ ["--ar" as string]: ar }}>
          <MediaImage src={shown} alt="" diagnosticId={shot.mediaId} onStatus={status} onDecoded={(w, h) => setAr(w / h)} className="g-pick-media"
            revision={shot.mediaId} />
          {crop && sameShape(cropShape, ar) && <span className="g-pick-crop" style={rectStyle(crop)} aria-hidden="true" />}
          {plain && <span className="g-pick-plain">{translate(language, "noLookPreview")}</span>}
          <span className="g-pick-badge" aria-hidden="true">{selected ? order : <Icon name="check" size={18} />}</span>
        </span>
      </button>
      {extra}
    </div>
  );
}
