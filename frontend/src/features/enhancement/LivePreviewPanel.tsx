import { useState } from "react";
import { useApp, useT } from "../../app/state";
import { api } from "../../shared/api";
import { formatTranslation } from "../../shared/i18n";
import type { LivePreviewSettings, LiveQuality } from "../../shared/types";
import { ErrorNote, LivePreview } from "../../shared/ui";
import { usePatchSettings } from "../studio/operator/usePatchSettings";
import { FacialAnalysis } from "./FacialAnalysis";
import { enhancementOf, presetName, useEnhancementPresets } from "./presets";
import { useLiveStatus } from "./useLiveStatus";

const round = (v: number | undefined) => Math.round(v ?? 0);

/** The live style on the camera preview: switch it on, set its quality, compare it with the camera.
 *  It shows the style that is applied (saved), not one still being tried out. */
export function LivePreviewPanel() {
  const { settings } = useApp();
  const { t } = useT();
  const { patch, busy, error, clear } = usePatchSettings();
  const e = enhancementOf(settings);
  const [watching, setWatching] = useState(false);
  const save = (live: Partial<LivePreviewSettings>) => patch({ enhancement: { live } }, t("enhSaved"));

  return (
    <section className="live-panel" aria-label={t("liveTitle")}>
      <h3>{t("liveTitle")}</h3>
      <ErrorNote error={error} onClose={clear} />
      <label className="check"><input type="checkbox" checked={e.live.enabled} disabled={busy} onChange={(ev) => { void save({ enabled: ev.target.checked }); }} /> {t("liveEnable")}</label>
      <p className="muted small">{t("liveHint")}</p>
      {e.live.enabled && <>
        <div className="live-options">
          <label>{t("liveQuality")}
            <select value={e.live.quality} disabled={busy} onChange={(ev) => { void save({ quality: ev.target.value as LiveQuality }); }}>
              <option value="performance">{t("liveQualityPerformance")}</option>
              <option value="balanced">{t("liveQualityBalanced")}</option>
              <option value="quality">{t("liveQualityBest")}</option>
            </select>
          </label>
          <label className="check"><input type="checkbox" checked={e.live.adaptiveQuality} disabled={busy} onChange={(ev) => { void save({ adaptiveQuality: ev.target.checked }); }} /> {t("liveAdaptive")}</label>
        </div>
        <button type="button" aria-expanded={watching} onClick={() => setWatching((v) => !v)}>{watching ? t("liveHide") : t("liveCompare")}</button>
        {watching && <Comparison />}
      </>}
      <FacialAnalysis />
    </section>
  );
}

/** The camera and the styled preview side by side, and how the processing is doing. Nothing runs until it is opened. */
function Comparison() {
  const { settings, camera } = useApp();
  const { t } = useT();
  const language = settings.language;
  const { presets } = useEnhancementPresets();
  const status = useLiveStatus(true, 1000);
  const [starting, setStarting] = useState(false);
  const [startFailed, setStartFailed] = useState(false);
  const start = () => {
    setStarting(true); setStartFailed(false);
    api.startLiveView().catch(() => setStartFailed(true)).finally(() => setStarting(false));
  };
  const look = status?.look ? presets.find((p) => p.id === status.look) : undefined;
  const lookName = status?.look ? (look ? presetName(look, language) : status.look) : "";
  const m = status?.metrics;
  const state = !status ? "" : status.fallback === "overload" ? t("liveFallbackBusy") : status.fallback === "error" ? t("liveFallbackError")
    : !status.look ? t("liveNoStyle") : status.processing ? formatTranslation(language, "liveRunning", { name: lookName, fps: round(m?.outputFps) }) : t("liveWaiting");

  return (
    <>
      {!camera.liveView && camera.device && <p><button type="button" disabled={starting} onClick={start}>{t("liveStartCamera")}</button>{startFailed && <span className="warn-text small" role="alert"> {t("errorCamera")}</span>}</p>}
      <div className="live-compare">
        <figure><LivePreview className="live-view" /><figcaption>{t("liveRaw")}</figcaption></figure>
        <figure><LivePreview className="live-view" styled /><figcaption>{lookName || t("liveStyled")}</figcaption></figure>
      </div>
      <p className={`small ${status?.fallback ? "warn-text" : "muted"}`} role="status">{state}</p>
      {m && <details className="live-diagnostics">
        <summary>{t("liveDiagnostics")}</summary>
        <dl>
          <dt>{t("liveCameraSize")}</dt><dd>{m.sourceWidth ? `${m.sourceWidth}×${m.sourceHeight} → ${m.width}×${m.height}` : "—"}</dd>
          <dt>{t("liveFps")}</dt><dd>{round(m.inputFps)} → {round(m.outputFps)}</dd>
          <dt>{t("liveLevel")}</dt><dd>{m.level.maxShort}p · ≤{m.level.maxFps} fps{m.yielding ? ` · ${t("liveYielding")}` : ""}</dd>
          <dt>{t("liveProcessing")}</dt><dd>p50 {round(m.processP50)} ms · p95 {round(m.processP95)} ms</dd>
          <dt>{t("liveAge")}</dt><dd>p50 {round(m.ageP50)} ms · p95 {round(m.ageP95)} ms</dd>
          <dt>{t("liveSteps")}</dt><dd>{round(m.decodeMs)} / {round(m.scaleMs)} / {round(m.gradeMs)} / {round(m.encodeMs)} ms</dd>
          <dt>{t("liveCounts")}</dt><dd>{m.dropped} / {m.errors} / {m.fallbacks}</dd>
          <dt>{t("liveLoad")}</dt><dd>CPU {round(status?.cpuPercent)}% · {status?.workingSetMb ?? 0} MB (max {status?.peakMb ?? 0} MB)</dd>
        </dl>
      </details>}
    </>
  );
}
