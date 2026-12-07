import { useEffect, useRef, useState } from "react";
import { api } from "../../shared/api";
import { useApp } from "../../app/state";
import { formatTranslation, translate, type TranslationKey } from "../../shared/i18n";
import { ErrorNote, useAction } from "../../shared/ui";
import { StateBlock } from "../studio/operator/parts";
import type { EnhancementSettings } from "../../shared/types";
import { BeforeAfter } from "../enhancement/PreviewImage";
import { GuestPolicyEditor } from "./GuestPolicyEditor";
import { beautyIsCustomized, beautyProfiles, enhancementDefaults, guestPolicyDefaults, presetDescription, presetName, useEnhancementPresets, usePreviewSource, useVisionStatus, type BeautyProfileId } from "../enhancement/presets";

async function fileToBase64(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}

/** Advanced controls for photo enhancement: default style, intensity, previews, .cube import and removal.
 *  The day-to-day switch lives on Studio → Prepare Booth; both edit the same settings object. */
export function EnhancementSection({ value, onChange }: { value?: EnhancementSettings; onChange: (v: EnhancementSettings) => void }) {
  const { settings, boot, toast } = useApp();
  const language = settings?.language;
  const t = (key: TranslationKey) => translate(language, key);
  const v = { ...enhancementDefaults, ...value };
  const { presets, state, reload, setPresets } = useEnhancementPresets();
  const preview = usePreviewSource();
  const vision = useVisionStatus();
  // what the preview shows: colour AND beauty settle together, so dragging a slider issues one render when it stops
  const [shown, setShown] = useState({ id: v.defaultPresetId, intensity: v.defaultIntensity, beauty: v.beauty });
  const file = useRef<HTMLInputElement>(null);
  const act = useAction();
  // a slider can move quickly: the preview follows once it settles (the beauty sliders included)
  const beautyKey = JSON.stringify(v.beauty);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown({ id: v.defaultPresetId, intensity: v.defaultIntensity, beauty: v.beauty }), 250);
    return () => window.clearTimeout(timer);
  }, [v.defaultPresetId, v.defaultIntensity, beautyKey]); // eslint-disable-line react-hooks/exhaustive-deps
  const selected = presets.find((p) => p.id === v.defaultPresetId);
  const builtins = presets.filter((p) => p.builtin), custom = presets.filter((p) => !p.builtin);
  const set = (patch: Partial<EnhancementSettings>) => onChange({ ...v, ...patch });
  const percent = Math.round(v.defaultIntensity * 100);
  const beauty = v.beauty;
  const customized = beauty.enabled && beautyIsCustomized(beauty);
  const usable = vision.state === "ready";
  const setBeauty = (patch: Partial<typeof beauty>) => set({ beauty: { ...beauty, ...patch } });
  const beautyRange = (key: "smoothing"|"toneBalance"|"illumination"|"texturePreservation"|"rednessCorrection", label: TranslationKey) => <label>{t(label)}
    <span className="enh-range"><input type="range" min={0} max={100} step={5} value={Math.round(beauty[key]*100)} aria-valuetext={`${Math.round(beauty[key]*100)}%`}
      onChange={(e) => setBeauty({ [key]: Number(e.target.value)/100 })} /><output>{Math.round(beauty[key]*100)}%</output></span>
  </label>;

  return (
    <section className="card enh-section" aria-labelledby="enh-title"><h3 id="enh-title">{t("enhSection")}</h3>
      <p className="muted small">{t("enhIntro")}</p>
      <ErrorNote error={act.error} onClose={act.clear} />
      {state === "loading" && <StateBlock kind="loading">{t("enhListLoading")}</StateBlock>}
      {state === "error" && <StateBlock kind="error" action={<button onClick={() => { void reload(); }}>{t("tryAgain")}</button>}>{t("enhListFailed")}</StateBlock>}
      <div className="form">
        <fieldset className="form"><legend>{t("beautyTitle")}</legend>
          <p className="muted small"><span className="enh-tile-badge">{t("beautyExperimental")}</span></p>
          <label>{t("beautyProfile")}<select aria-label={t("beautyProfile")} value={customized ? "custom" : beauty.profile} onChange={(e) => set({ beauty: { ...beautyProfiles[e.target.value as BeautyProfileId] } })}>
            <option value="off">{t("beautyOff")}</option>
            <option value="natural" disabled={!usable && beauty.profile !== "natural"}>{t("beautyNatural")}</option>
            <option value="soft" disabled={!usable && beauty.profile !== "soft"}>{t("beautySoft")}</option>
            <option value="studio" disabled={!usable && beauty.profile !== "studio"}>{t("beautyStudio")}</option>
            {customized && <option value="custom" disabled>{`${t(`beauty${beauty.profile.charAt(0).toUpperCase()}${beauty.profile.slice(1)}` as TranslationKey)} (${t("beautyCustom").toLowerCase()})`}</option>}
          </select></label>
          {(vision.state === "unavailable" || vision.state === "error") && <p className="warn-text small" role="alert">
            {beauty.enabled ? t("beautyOnButUnavailable") : vision.state === "error" ? t("beautyStatusError") : t("beautyUnavailable")}{" "}
            <button type="button" onClick={() => { void vision.check(); }}>{t("beautyRecheck")}</button>
          </p>}
          <label className="check"><input type="checkbox" checked={beauty.enabled} disabled={!beauty.enabled && !usable} onChange={(e) => set({ beauty: { ...(e.target.checked ? beautyProfiles.natural : beautyProfiles.off) } })} /> {t("beautyEnable")}</label>
          <label className="check"><input type="checkbox" checked={beauty.protectSkinColors} disabled={!beauty.enabled} onChange={(e) => setBeauty({ protectSkinColors: e.target.checked })} /> {t("beautyProtect")}</label>
          {beautyRange("smoothing","beautySmoothing")}{beautyRange("toneBalance","beautyTone")}{beautyRange("illumination","beautyLight")}{beautyRange("texturePreservation","beautyTexture")}{beautyRange("rednessCorrection","beautyRedness")}
        </fieldset>
        <label className="check"><input type="checkbox" checked={v.enabled} onChange={(e) => set({ enabled: e.target.checked })} /> {t("enhEnable")}</label>
        {!v.enabled && <p className="muted small">{t("enhOffNote")}</p>}
        <label>{t("enhStyle")}
          <select aria-label={t("enhStyle")} value={v.defaultPresetId} onChange={(e) => {
            const p = presets.find((x) => x.id === e.target.value);
            set({ defaultPresetId: e.target.value, ...(p && p.id !== "original" ? { defaultIntensity: p.defaultIntensity } : {}) });
          }}>
            {!selected && <option value={v.defaultPresetId}>{v.defaultPresetId}</option>}
            <optgroup label={t("enhBuiltinGroup")}>{builtins.map((p) => <option key={p.id} value={p.id}>{presetName(p, language)}</option>)}</optgroup>
            {custom.length > 0 && <optgroup label={t("enhCustomGroup")}>{custom.map((p) => <option key={p.id} value={p.id}>{presetName(p, language)}</option>)}</optgroup>}
          </select>
        </label>
        {selected && presetDescription(selected, language) && <p className="muted small">{presetDescription(selected, language)}</p>}
        {state === "ready" && !selected && <p className="warn-text small">{t("enhUnavailable")}</p>}
        <label>{t("enhIntensity")}
          <span className="enh-range">
            <input type="range" min={0} max={100} step={5} value={percent} disabled={v.defaultPresetId === "original"}
              aria-valuetext={`${percent}%`} onChange={(e) => set({ defaultIntensity: Number(e.target.value) / 100 })} />
            <output>{percent}%</output>
          </span>
        </label>
      </div>
      {boot?.mediaBase && state !== "error" && <>
        {!preview.resolving && <BeforeAfter preset={shown.id} name={selected ? presetName(selected, language) : t("enhPreviewAfter")} intensity={shown.intensity} source={preview.source} beauty={shown.beauty} />}
        <label className="check small"><input type="checkbox" checked={!preview.isSample} disabled={!preview.hasPhoto && preview.isSample}
          onChange={(e) => preview.setSource(e.target.checked ? "latest" : "sample")} /> {t("enhPreviewLatest")}</label>
        {preview.isSample && <p className="muted small">{t("enhPreviewSample")}</p>}
      </>}
      <div className="row tight">
        <button onClick={() => set({ defaultPresetId: enhancementDefaults.defaultPresetId, defaultIntensity: enhancementDefaults.defaultIntensity })}>{t("enhReset")}</button>
        <button disabled={act.busy} onClick={() => file.current?.click()}>{t("enhImportLut")}</button>
        {selected && !selected.builtin && <button className="danger" disabled={act.busy} onClick={() => act.run(async () => {
          await api.removeEnhancementPreset(selected.id);
          setPresets(await api.enhancementPresets());
          set({ defaultPresetId: enhancementDefaults.defaultPresetId, defaultIntensity: enhancementDefaults.defaultIntensity });
          toast(t("enhRemoved"));
        })}>{t("enhRemoveStyle")}</button>}
        <input ref={file} type="file" accept=".cube" hidden aria-hidden="true" onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (!f) return;
          void act.run(async () => {
            const p = await api.importEnhancementLUT(f.name, await fileToBase64(f));
            setPresets(await api.enhancementPresets());
            set({ defaultPresetId: p.id, defaultIntensity: p.defaultIntensity });
            toast(formatTranslation(language, "enhImported", { name: presetName(p, language) }));
          });
        }} />
      </div>
      <p className="muted small">{t("enhImportHint")}</p>
      <GuestPolicyEditor value={{ ...guestPolicyDefaults, ...v.guest }} onChange={(guest) => set({ guest })} presets={presets} language={language} skinReady={usable || vision.state === "loading"} fileToBase64={fileToBase64} />
    </section>
  );
}
