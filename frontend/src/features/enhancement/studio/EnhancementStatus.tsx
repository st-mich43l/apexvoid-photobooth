import { useApp, useT } from "../../../app/state";
import type { TranslationKey } from "../../../shared/i18n";
import type { EnhancementPreset, StudioPreview } from "../../../shared/types";
import { beautyIsCustomized, presetName } from "../presets";
import { profileKey } from "./BeautyControls";

const reasons: Record<string, TranslationKey> = {
  beauty_unavailable: "esReasonUnavailable", beauty_analysis_failed: "esReasonFailed", no_face_detected: "esReasonNoFace", no_reliable_skin_mask: "esReasonNoMask",
};

/** What the picture on screen really contains, taken from the render that produced it (never from the requested settings). */
export function EnhancementStatus({ preview, presets, busy, analysing, stale }: { preview: StudioPreview | null; presets: EnhancementPreset[]; busy: boolean; analysing: boolean; stale: boolean }) {
  const { settings } = useApp();
  const { t, tf } = useT();
  const preset = preview ? presets.find((p) => p.id === preview.color.presetId) : undefined;
  let colour = "", skin = "";
  if (preview) {
    const c = preview.color, b = preview.beauty;
    colour = c.applied ? tf("esColourApplied", { name: preset ? presetName(preset, settings?.language) : c.presetId, percent: Math.round(c.intensity * 100) })
      : c.fallback ? t("esColourFallback") : t("esColourNone");
    const name = t(profileKey(b.config.profile || "off"));
    const profile = b.requested && beautyIsCustomized(b.config) ? tf("beautyCustomizedProfile", { profile: name }) : name;
    skin = b.applied ? tf("esSkinApplied", { profile, faces: preview.faces })
      : b.requested ? tf("esSkinNotApplied", { reason: t(reasons[b.reason ?? ""] ?? "esReasonFailed") }) : t("esSkinOff");
  }
  return (
    <div className="es-status">
      <p className="es-working" role="status">
        {busy && <><span className="spinner" aria-hidden="true" /> {analysing ? t("esAnalysingRender") : t("esRendering")}{stale && ` ${t("esStale")}`}</>}
      </p>
      {preview && <>
        <ul className="es-applied" aria-label={t("esApplied")}>
          <li className={preview.color.applied ? "on" : preview.color.fallback ? "warn" : ""}>{colour}</li>
          <li className={preview.beauty.applied ? "on" : preview.beauty.requested ? "warn" : ""}>{skin}</li>
          <li>{tf(preview.fullResolution ? "esFullSize" : "esPreviewSize", { width: preview.width, height: preview.height })}</li>
        </ul>
        <details className="es-details">
          <summary>{t("esDetails")}</summary>
          <dl className="es-facts">
            <dt>{t("esSourceRevision")}</dt><dd><code>{preview.source} · {preview.sourceRevision.slice(0, 12)}</code></dd>
            <dt>{t("esConfig")}</dt><dd><code>{preview.configHash.slice(0, 12)}</code></dd>
            <dt>{t("esVersions")}</dt><dd><code>{preview.processingVersion} · {preview.analysisRecipe}</code></dd>
            <dt>{t("esFaces")}</dt><dd>{preview.faces < 0 ? t("esNotAnalysed") : preview.faces}</dd>
            <dt>{t("esRenderTime")}</dt><dd>{preview.cached ? t("esFromCache") : tf("esMs", { ms: preview.renderMs + preview.analysisMs })}</dd>
          </dl>
        </details>
      </>}
    </div>
  );
}
