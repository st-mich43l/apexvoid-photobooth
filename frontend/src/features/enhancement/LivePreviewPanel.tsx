import { useState } from "react";
import { useApp, useT } from "../../app/state";
import { api } from "../../shared/api";
import { formatTranslation } from "../../shared/i18n";
import type { TranslationKey } from "../../shared/i18n";
import type { LiveBeautySettings, LiveMode, LivePreviewSettings, LiveQuality } from "../../shared/types";
import { Badge, ErrorNote, LivePreview } from "../../shared/ui";
import { usePatchSettings } from "../studio/operator/usePatchSettings";
import { FacialAnalysis } from "./FacialAnalysis";
import { enhancementOf, presetName, useEnhancementPresets } from "./presets";
import { useLiveStatus } from "./useLiveStatus";

const round = (v: number | undefined) => Math.round(v ?? 0);
const pct = (v: number) => Math.round(v * 100);
const modes: { id: LiveMode; key: TranslationKey }[] = [{ id: "color", key: "liveModeColor" }, { id: "beauty", key: "liveModeBeauty" }, { id: "both", key: "liveModeBoth" }];
const modeKey = (m: string | undefined): TranslationKey => m === "color" ? "liveModeColor" : m === "beauty" ? "liveModeBeauty" : m === "both" ? "liveModeBoth" : "liveModeOriginal";
const reasonKey: Record<string, TranslationKey> = {
  models_unavailable: "liveReasonModels", unsupported_frames: "liveReasonUnsupported", analysis_failing: "liveReasonFailing",
  capture_priority: "liveReasonCapture", overload: "liveReasonOverload", starting: "liveReasonStarting",
};

/** The live style on the camera preview: switch it on, set its quality, compare it with the camera.
 *  It shows the style that is applied (saved), not one still being tried out. */
export function LivePreviewPanel() {
  const { settings } = useApp();
  const { t } = useT();
  const { patch, busy, error, clear } = usePatchSettings();
  const e = enhancementOf(settings);
  const [watching, setWatching] = useState(false);
  const save = (live: Partial<Omit<LivePreviewSettings, "beauty">> & { beauty?: Partial<LiveBeautySettings> }) => patch({ enhancement: { live } }, t("enhSaved"));
  const retouches = e.live.mode !== "color";

  return (
    <section className="live-panel" aria-label={t("liveTitle")}>
      <h3>{t("liveTitle")}</h3>
      <ErrorNote error={error} onClose={clear} />
      <label className="check"><input type="checkbox" checked={e.live.enabled} disabled={busy} onChange={(ev) => { void save({ enabled: ev.target.checked }); }} /> {t("liveEnable")}</label>
      <p className="muted small">{t("liveHint")}</p>
      {e.live.enabled && <>
        <div className="es-seg" role="radiogroup" aria-label={t("liveMode")}>
          {modes.map((m) => (
            <button key={m.id} type="button" role="radio" aria-checked={e.live.mode === m.id} className={e.live.mode === m.id ? "on" : ""} disabled={busy}
              onClick={() => { if (e.live.mode !== m.id) void save({ mode: m.id }); }}>{t(m.key)}</button>
          ))}
        </div>
        {retouches && <div className="live-beauty">
          <p><Badge kind="warn">{t("liveBeautyExperimental")}</Badge></p>
          <p className="muted small">{t("liveBeautyHint")}</p>
          <p className={`small ${e.beauty.enabled ? "muted" : "warn-text"}`}>
            {e.beauty.enabled ? formatTranslation(settings.language, "liveBeautyStrengths", { smoothing: pct(e.beauty.smoothing), texture: pct(e.beauty.texturePreservation), tone: pct(e.beauty.toneBalance), redness: pct(e.beauty.rednessCorrection), light: pct(e.beauty.illumination) }) : t("liveBeautyNone")}
          </p>
          <div className="es-seg" role="radiogroup" aria-label={t("liveBeautyFaces")}>
            {([1, 2] as const).map((n) => (
              <button key={n} type="button" role="radio" aria-checked={e.live.beauty.maxFaces === n} className={e.live.beauty.maxFaces === n ? "on" : ""} disabled={busy}
                onClick={() => { if (e.live.beauty.maxFaces !== n) void save({ beauty: { maxFaces: n } }); }}>{t(n === 1 ? "liveBeautyFacesOne" : "liveBeautyFacesTwo")}</button>
            ))}
          </div>
          <label className="check"><input type="checkbox" checked={e.live.beauty.allowInBooth} disabled={busy} onChange={(ev) => { void save({ beauty: { allowInBooth: ev.target.checked } }); }} /> {t("liveBeautyBooth")}</label>
          <p className="muted small">{t("liveBeautyBoothHint")}</p>
        </div>}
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
      {m?.beauty?.requested && <details className="live-diagnostics">
        <summary>{t("liveBeautyDiagnostics")}</summary>
        <dl>
          <dt>{t("liveRequestedMode")}</dt><dd>{t(modeKey(status?.requestedMode))}</dd>
          <dt>{t("liveEffectiveMode")}</dt><dd>{t(modeKey(status?.effectiveMode))}</dd>
          <dt>{t("liveBeautyAvailable")}</dt><dd>{t(m.beauty.available ? "liveBeautyAvailableYes" : "liveBeautyAvailableNo")}</dd>
          <dt>{t("liveBeautyNow")}</dt><dd>{m.beauty.faces} / {m.beauty.maxFaces}</dd>
          <dt>{t("liveFps")}</dt><dd>{round(m.inputFps)} → {round(m.outputFps)}</dd>
          <dt>{t("liveProcessing")}</dt><dd>p50 {round(m.processP50)} ms · p95 {round(m.processP95)} ms</dd>
          <dt>{t("liveBeautyCost")}</dt><dd>p50 {round(m.beauty.p50)} ms · p95 {round(m.beauty.p95)} ms</dd>
          <dt>{t("liveBeautyStage")}</dt><dd>{m.beauty.stage}</dd>
          <dt>{t("liveBeautyRejected")}</dt><dd>{m.beauty.rejected}{Object.keys(m.beauty.reasons ?? {}).length > 0 ? ` (${Object.entries(m.beauty.reasons).sort((a, b) => b[1] - a[1]).slice(0, 4).map(([k, v]) => `${k} ${v}`).join(", ")})` : ""}</dd>
          {m.beauty.reason && <><dt>{t("liveBeautyWhy")}</dt><dd>{reasonKey[m.beauty.reason] ? t(reasonKey[m.beauty.reason]) : m.beauty.reason}</dd></>}
        </dl>
      </details>}
    </>
  );
}
