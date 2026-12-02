import { useEffect, useRef, useState } from "react";
import { useApp, useT } from "../../app/state";
import { ErrorNote } from "../../shared/ui";
import { Fact, PrepCard, StateBlock } from "../studio/operator/parts";
import { usePatchSettings } from "../studio/operator/usePatchSettings";
import type { EnhancementPreset, EnhancementSettings } from "../../shared/types";
import { api } from "../../shared/api";
import { BeforeAfter } from "./PreviewImage";
import { StyleGallery } from "./StyleGallery";
import { activeStyle, beautyProfiles, enhancementOf, presetName, useEnhancementPresets, usePreviewSource } from "./presets";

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
  const [visionState, setVisionState] = useState<"loading"|"ready"|"unavailable"|"error">("loading");
  useEffect(() => { let live = true; void api.skinEnhancementStatus().then((status) => { if (live) setVisionState(status.state === "ready" ? "ready" : "unavailable"); }).catch(() => { if (live) setVisionState("error"); }); return () => { live = false; }; }, []);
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
  const view = state === "error" || (e.enabled && active.unavailable) ? "warning" : e.enabled ? "ready" : "info";
  const choose = (p: EnhancementPreset) => { if (p.id !== e.defaultPresetId) void save({ defaultPresetId: p.id }); };

  return (
    <>
      <PrepCard id="enhancement" icon="sparkle" title={t("enhSection")} view={view} pillLabel={e.enabled ? t("enhOn") : t("enhOff")}
        actions={<><button onClick={() => setChoosing(true)}>{t("enhChooseStyle")}</button><button onClick={() => go("settings")}>{t("enhAdvanced")}</button></>}>
        <ErrorNote error={error} onClose={clear} />
        {state === "error" && <StateBlock kind="error" action={<button onClick={() => { void reload(); }}>{t("tryAgain")}</button>}>{t("enhListFailed")}</StateBlock>}
        <label className="check enh-switch"><input type="checkbox" role="switch" checked={e.enabled} disabled={busy} onChange={(ev) => { void save({ enabled: ev.target.checked }); }} /> {t("enhEnable")}</label>
        <label>{t("beautyTitle")}
          <select aria-label={t("beautyProfile")} value={e.beauty.profile} disabled={busy || visionState !== "ready"} onChange={(ev) => {
            const profile = ev.target.value as keyof typeof beautyProfiles;
            void save({ beauty: { ...beautyProfiles[profile] } });
          }}>
            <option value="off">{t("beautyOff")}</option><option value="natural">{t("beautyNatural")}</option>
            <option value="soft">{t("beautySoft")}</option><option value="studio">{t("beautyStudio")}</option>
          </select>
        </label>
        {visionState === "unavailable" && <p className="warn-text small">{t("beautyUnavailable")}</p>}
        <dl className="facts">
          <Fact label={t("enhActive")}>
            {!e.enabled ? <span className="muted">{t("enhActiveOff")}</span>
              : active.unavailable ? <span className="warn-text">{t("enhUnavailable")}</span>
              : <strong>{name} · {active.percent}%</strong>}
          </Fact>
        </dl>
        <label className="enh-intensity">{t("enhIntensity")}
          <span className="enh-range">
            <input type="range" min={0} max={100} step={5} value={percent} disabled={busy || e.defaultPresetId === "original"} aria-label={t("enhIntensity")} aria-valuetext={`${percent}%`}
              onChange={(ev) => setPercent(Number(ev.target.value))} onPointerUp={commitPercent} onKeyUp={commitPercent} onBlur={commitPercent} />
            <output>{percent}%</output>
          </span>
        </label>
        {state === "ready" && !active.unavailable && <BeforeAfter preset={e.defaultPresetId} name={name} intensity={percent / 100} source={preview.source} width={360} beauty={e.beauty} />}
        <p className="muted small">{t("enhPanelHint")}</p>
      </PrepCard>
      {choosing && <StyleGallery presets={presets} state={state} onRetry={() => { void reload(); }} selectedId={e.defaultPresetId} intensity={percent / 100}
        source={preview.source} onSource={preview.setSource} hasPhoto={preview.hasPhoto} onSelect={choose} onClose={() => setChoosing(false)} />}
    </>
  );
}
