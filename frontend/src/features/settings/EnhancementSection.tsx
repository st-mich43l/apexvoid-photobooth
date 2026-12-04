import { useEffect, useRef, useState } from "react";
import { api } from "../../shared/api";
import { useApp } from "../../app/state";
import { formatTranslation, translate, type TranslationKey } from "../../shared/i18n";
import { ErrorNote, useAction } from "../../shared/ui";
import { StateBlock } from "../studio/operator/parts";
import type { EnhancementSettings } from "../../shared/types";
import { BeforeAfter } from "../enhancement/PreviewImage";
import { beautyProfiles, enhancementDefaults, presetDescription, presetName, useEnhancementPresets, usePreviewSource } from "../enhancement/presets";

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
  const [shown, setShown] = useState({ id: v.defaultPresetId, intensity: v.defaultIntensity });
  const file = useRef<HTMLInputElement>(null);
  const act = useAction();
  // the slider can move quickly: the preview follows once it settles
  useEffect(() => {
    const timer = window.setTimeout(() => setShown({ id: v.defaultPresetId, intensity: v.defaultIntensity }), 250);
    return () => window.clearTimeout(timer);
  }, [v.defaultPresetId, v.defaultIntensity]);
  const selected = presets.find((p) => p.id === v.defaultPresetId);
  const builtins = presets.filter((p) => p.builtin), custom = presets.filter((p) => !p.builtin);
  const set = (patch: Partial<EnhancementSettings>) => onChange({ ...v, ...patch });
  const percent = Math.round(v.defaultIntensity * 100);
  const beauty = v.beauty;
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
          <label>{t("beautyProfile")}<select aria-label={t("beautyProfile")} value={beauty.profile} onChange={(e) => set({ beauty: { ...beautyProfiles[e.target.value as keyof typeof beautyProfiles] } })}>
            <option value="off">{t("beautyOff")}</option><option value="natural">{t("beautyNatural")}</option><option value="soft">{t("beautySoft")}</option><option value="studio">{t("beautyStudio")}</option>
          </select></label>
          <label className="check"><input type="checkbox" checked={beauty.enabled} onChange={(e) => set({ beauty: { ...(e.target.checked ? beautyProfiles.natural : beautyProfiles.off) } })} /> {t("beautyEnable")}</label>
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
        <BeforeAfter preset={shown.id} name={selected ? presetName(selected, language) : t("enhPreviewAfter")} intensity={shown.intensity} source={preview.source} beauty={beauty} />
        <label className="check small"><input type="checkbox" checked={preview.source === "latest"} disabled={!preview.hasPhoto && preview.source === "sample"}
          onChange={(e) => preview.setSource(e.target.checked ? "latest" : "sample")} /> {t("enhPreviewLatest")}</label>
        {preview.source === "sample" && <p className="muted small">{t("enhPreviewSample")}</p>}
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
    </section>
  );
}
