import { useT } from "../../../app/state";
import type { Mode } from "./ComparisonStage";

const MODES = [["split", "esModeSplit"], ["side", "esModeSide"], ["enhanced", "esModeEnhanced"], ["original", "esModeOriginal"]] as const;

export function ComparisonToolbar({ mode, onMode, zoom, onZoom, onFit, onActual, onFace, faceBusy, disabled }: {
  mode: Mode; onMode: (m: Mode) => void; zoom: number; onZoom: (factor: number) => void; onFit: () => void; onActual: () => void;
  onFace: () => void; faceBusy: boolean; disabled: boolean;
}) {
  const { t } = useT();
  return (
    <div className="es-toolbar" role="toolbar" aria-label={t("esToolbar")}>
      <div className="es-seg" role="radiogroup" aria-label={t("esCompare")}>
        {MODES.map(([id, label]) => <button key={id} type="button" role="radio" aria-checked={mode === id} className={mode === id ? "on" : ""} onClick={() => onMode(id)}>{t(label)}</button>)}
      </div>
      <div className="es-seg">
        <button type="button" onClick={() => onZoom(0.8)} disabled={disabled || zoom <= 1} aria-label={t("esZoomOut")}>−</button>
        <button type="button" onClick={onFit} disabled={disabled}>{t("esFit")}</button>
        <button type="button" onClick={() => onZoom(1.25)} disabled={disabled} aria-label={t("esZoomIn")}>+</button>
        <button type="button" onClick={onActual} disabled={disabled} title={t("esActualHint")}>1:1</button>
        <button type="button" onClick={onFace} disabled={disabled || faceBusy}>{t("esFaceDetail")}</button>
      </div>
    </div>
  );
}
