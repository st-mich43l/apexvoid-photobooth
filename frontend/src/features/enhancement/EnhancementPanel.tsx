import { useEffect, useRef, useState } from "react";
import { useApp, useT } from "../../app/state";
import { ErrorNote } from "../../shared/ui";
import { Fact, PrepCard, StateBlock } from "../studio/operator/parts";
import { usePatchSettings } from "../studio/operator/usePatchSettings";
import type { EnhancementPreset, EnhancementSettings } from "../../shared/types";
import { LivePreviewPanel } from "./LivePreviewPanel";
import { BeforeAfter } from "./PreviewImage";
import { StyleGallery } from "./StyleGallery";
import { activeStyle, beautyIsCustomized, beautyProfiles, enhancementOf, presetName, useEnhancementPresets, usePreviewSource, useVisionStatus, type BeautyProfileId } from "./presets";

/** Studio → Prepare Booth: switch photo enhancement on or off, see the active style, choose it visually, set its intensity.
 *  Everything saves immediately through the one PatchSettings path (the Settings page edits the same object). */
export function EnhancementPanel({ go }: { go: (page: string) => void }) {
  const { settings } = useApp();
  const { t } = useT();
  const language = settings.language;
  const { patch, busy, error, clear } = usePatchSettings();
  const { presets, state, reload } = useEnhancementPresets();
  const preview = usePreviewSource();
  const [choosing, setChoosing] = useState(false);
  const vision = useVisionStatus();
  const e = enhancementOf(settings);
  const active = activeStyle(settings, presets, state === "ready");
  const [percent, setPercent] = useState(active.percent);
  const lastSent = useRef<number | null>(null);
  useEffect(() => { setPercent(active.percent); lastSent.current = null; }, [active.percent]);
  // only the changed field is sent: the backend merges it into its current values, so quick successive changes cannot undo each other
  const save = (next: Partial<EnhancementSettings>) => patch({ enhancement: next }, t("enhSaved"));
  const commitPercent = () => {
    // keyup, pointer-up and blur can all follow one change: send each value once
    if (percent === active.percent || lastSent.current === percent) return;
    lastSent.current = percent;
    void save({ defaultIntensity: percent / 100 });
  };
  const name = active.preset ? presetName(active.preset, language) : e.defaultPresetId;
  const beautyDown = e.beauty.enabled && (vision.state === "unavailable" || vision.state === "error");
  const view = state === "error" || (e.enabled && active.unavailable) || beautyDown ? "warning" : active.active ? "ready" : "info";
  const choose = (p: EnhancementPreset) => { if (p.id !== e.defaultPresetId) void save({ defaultPresetId: p.id }); };

  return (
    <>
      <PrepCard id="enhancement" icon="sparkle" title={t("enhSection")} view={view} pillLabel={active.active ? t("enhOn") : t("enhOff")}
        actions={<><button className="primary" onClick={() => go("enhance")}>{t("esOpen")}</button><button onClick={() => setChoosing(true)}>{t("enhChooseStyle")}</button><button onClick={() => go("settings")}>{t("enhAdvanced")}</button></>}>
        <ErrorNote error={error} onClose={clear} />
        {state === "error" && <StateBlock kind="error" action={<button onClick={() => { void reload(); }}>{t("tryAgain")}</button>}>{t("enhListFailed")}</StateBlock>}
        <label className="check enh-switch"><input type="checkbox" role="switch" checked={e.enabled} disabled={busy} onChange={(ev) => { void save({ enabled: ev.target.checked }); }} /> {t("enhEnable")}</label>
        <BeautyControl value={e.beauty} runtime={vision} busy={busy} onProfile={(profile) => { void save({ beauty: { ...beautyProfiles[profile] } }); }} />
        <dl className="facts">
          <Fact label={t("enhActive")}>
            {!active.active && !active.unavailable ? <span className="muted">{t("enhActiveOff")}</span>
              : active.unavailable ? <span className="warn-text">{t("enhUnavailable")}</span>
              : <strong>{[active.grading ? `${name} · ${active.percent}%` : "", active.beauty.enabled ? `${t("beautyTitle")}: ${beautyLabel(t, e.beauty)}` : ""].filter(Boolean).join(" + ")}</strong>}
          </Fact>
        </dl>
        <label className="enh-intensity">{t("enhIntensity")}
          <span className="enh-range">
            <input type="range" min={0} max={100} step={5} value={percent} disabled={busy || e.defaultPresetId === "original"} aria-label={t("enhIntensity")} aria-valuetext={`${percent}%`}
              onChange={(ev) => setPercent(Number(ev.target.value))} onPointerUp={commitPercent} onKeyUp={commitPercent} onBlur={commitPercent} />
            <output>{percent}%</output>
          </span>
        </label>
        {state === "ready" && !active.unavailable && !preview.resolving && <BeforeAfter preset={e.defaultPresetId} name={name} intensity={percent / 100} source={preview.source} width={360} beauty={e.beauty} />}
        <p className="muted small">{t("enhPanelHint")}</p>
        <LivePreviewPanel />
      </PrepCard>
      {choosing && <StyleGallery presets={presets} state={state} onRetry={() => { void reload(); }} selectedId={e.defaultPresetId} intensity={percent / 100}
        source={preview.source} onSource={preview.setSource} hasPhoto={preview.hasPhoto} beauty={e.beauty} onSelect={choose} onClose={() => setChoosing(false)} />}
    </>
  );
}

type TFn = ReturnType<typeof useT>["t"];
const beautyLabel = (t: TFn, b: EnhancementSettings["beauty"]) => {
  const base = t(`beauty${b.profile.charAt(0).toUpperCase()}${b.profile.slice(1)}` as Parameters<TFn>[0]);
  return beautyIsCustomized(b) ? `${base} (${t("beautyCustom").toLowerCase()})` : base;
};

/** The skin-enhancement profile. "Off" is always selectable, so an operator can switch it off even when the runtime is unavailable
 *  or its status could not be read; turning it on needs a ready runtime. A failed status check can be repeated. */
function BeautyControl({ value, runtime, busy, onProfile }: { value: EnhancementSettings["beauty"]; runtime: ReturnType<typeof useVisionStatus>; busy: boolean; onProfile: (p: BeautyProfileId) => void }) {
  const { t } = useT();
  const customized = value.enabled && beautyIsCustomized(value);
  const usable = runtime.state === "ready";
  return (
    <div className="beauty-control">
      <label>{t("beautyTitle")} <span className="enh-tile-badge">{t("beautyExperimental")}</span>
        <select aria-label={t("beautyProfile")} value={customized ? "custom" : value.profile} disabled={busy} onChange={(ev) => onProfile(ev.target.value as BeautyProfileId)}>
          <option value="off">{t("beautyOff")}</option>
          <option value="natural" disabled={!usable && value.profile !== "natural"}>{t("beautyNatural")}</option>
          <option value="soft" disabled={!usable && value.profile !== "soft"}>{t("beautySoft")}</option>
          <option value="studio" disabled={!usable && value.profile !== "studio"}>{t("beautyStudio")}</option>
          {customized && <option value="custom" disabled>{beautyLabel(t, value)}</option>}
        </select>
      </label>
      {runtime.state === "loading" && <p className="muted small" role="status">{t("beautyChecking")}</p>}
      {(runtime.state === "unavailable" || runtime.state === "error") && <p className="warn-text small" role="alert">
        {value.enabled ? t("beautyOnButUnavailable") : runtime.state === "error" ? t("beautyStatusError") : t("beautyUnavailable")}{" "}
        <button type="button" onClick={() => { void runtime.check(); }}>{t("beautyRecheck")}</button>
      </p>}
    </div>
  );
}
