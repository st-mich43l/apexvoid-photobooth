import { useT } from "../../../app/state";
import { ErrorNote } from "../../../shared/ui";
import { runtimeLabel } from "./BeautyControls";
import type { RuntimeState, useStudioAnalysis } from "./useStudioData";

export interface Layers { faces: boolean; mask: boolean; protectedAreas: boolean }

/** Optional technical view for the operator. Closed by default; nothing is analysed until it is opened. */
export function AnalysisInspector({ open, onOpen, analysis, layers, onLayers, runtime, renderMs }: {
  open: boolean; onOpen: (v: boolean) => void; analysis: ReturnType<typeof useStudioAnalysis>; layers: Layers; onLayers: (l: Layers) => void;
  runtime: RuntimeState; renderMs?: number;
}) {
  const { t, tf } = useT();
  const a = analysis.data;
  const toggle = (key: keyof Layers, label: Parameters<typeof t>[0]) => (
    <label className="check"><input type="checkbox" checked={layers[key]} disabled={!a} onChange={(e) => onLayers({ ...layers, [key]: e.target.checked })} /> {t(label)}</label>
  );
  return (
    <details className="es-group" open={open} onToggle={(e) => onOpen((e.currentTarget as HTMLDetailsElement).open)}>
      <summary><span>{t("esInspector")}</span></summary>
      {open && <>
        <p className="muted small">{t("esInspectorNote")}</p>
        {analysis.loading && <p className="muted small" role="status">{t("esAnalysing")}</p>}
        <ErrorNote error={analysis.error} />
        {analysis.error && <button type="button" onClick={() => { void analysis.load(); }}>{t("tryAgain")}</button>}
        {toggle("faces", "esShowFaces")}
        {toggle("mask", "esShowMask")}
        {toggle("protectedAreas", "esShowProtected")}
        <dl className="es-facts">
          <dt>{t("esRuntime")}</dt><dd>{t(runtimeLabel[runtime])}</dd>
          <dt>{t("esFaces")}</dt><dd>{a ? a.faces.length : "—"}</dd>
          <dt>{t("esCoverage")}</dt><dd>{a ? `${(a.skinCoverage * 100).toFixed(1)}%` : "—"}</dd>
          <dt>{t("esAnalysisTime")}</dt><dd>{a ? (a.cached ? t("esFromCache") : tf("esMs", { ms: a.analysisMs })) : "—"}</dd>
          <dt>{t("esRenderTime")}</dt><dd>{renderMs === undefined ? "—" : tf("esMs", { ms: renderMs })}</dd>
        </dl>
      </>}
    </details>
  );
}
