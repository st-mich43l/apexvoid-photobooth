import { useEffect, useRef, useState } from "react";
import { api } from "../../shared/api";
import { useApp } from "../../app/state";
import { formatTranslation, translate, type TranslationKey } from "../../shared/i18n";
import { ErrorNote, useAction } from "../../shared/ui";
import type { EnhancementPreset, EnhancementSettings } from "../../shared/types";

export const enhancementDefaults: EnhancementSettings = { enabled: false, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, allowGuestSelection: false };

/** A preset's display name: built-ins are translated, custom names are shown as the operator typed them. */
export function presetName(p: EnhancementPreset, language?: string): string {
  return p.nameKey ? translate(language, p.nameKey as TranslationKey) : p.name || p.id;
}

async function fileToBase64(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(bin);
}

/** Compact operator controls for PE-1: on/off, default style, intensity, before/after preview, LUT import. */
export function EnhancementSection({ value, onChange }: { value?: EnhancementSettings; onChange: (v: EnhancementSettings) => void }) {
  const { settings, boot, toast } = useApp();
  const language = settings?.language;
  const t = (key: TranslationKey) => translate(language, key);
  const v = { ...enhancementDefaults, ...value };
  const [presets, setPresets] = useState<EnhancementPreset[]>([]);
  const [source, setSource] = useState<"sample" | "latest">("sample");
  const [shown, setShown] = useState({ id: v.defaultPresetId, intensity: v.defaultIntensity });
  const file = useRef<HTMLInputElement>(null);
  const act = useAction();
  useEffect(() => { void api.enhancementPresets?.().then((l) => setPresets(l ?? [])).catch(() => setPresets([])); }, []);
  // the slider can move quickly: the preview follows once it settles
  useEffect(() => {
    const timer = window.setTimeout(() => setShown({ id: v.defaultPresetId, intensity: v.defaultIntensity }), 250);
    return () => window.clearTimeout(timer);
  }, [v.defaultPresetId, v.defaultIntensity]);
  const selected = presets.find((p) => p.id === v.defaultPresetId);
  const builtins = presets.filter((p) => p.builtin), custom = presets.filter((p) => !p.builtin);
  const set = (patch: Partial<EnhancementSettings>) => onChange({ ...v, ...patch });
  const previewUrl = (id: string, intensity: number) => boot?.mediaBase
    ? `${boot.mediaBase}/enhance/preview?preset=${encodeURIComponent(id)}&intensity=${intensity}&w=480&src=${source}&t=${boot.mediaToken}`
    : "";
  const percent = Math.round(v.defaultIntensity * 100);

  return (
    <section className="card enh-section" aria-labelledby="enh-title"><h3 id="enh-title">{t("enhSection")}</h3>
      <p className="muted small">{t("enhIntro")}</p>
      <ErrorNote error={act.error} onClose={act.clear} />
      <div className="form">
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
        {selected?.descriptionKey && <p className="muted small">{t(selected.descriptionKey as TranslationKey)}</p>}
        <label>{t("enhIntensity")}
          <span className="enh-range">
            <input type="range" min={0} max={100} step={5} value={percent} disabled={v.defaultPresetId === "original"}
              aria-valuetext={`${percent}%`} onChange={(e) => set({ defaultIntensity: Number(e.target.value) / 100 })} />
            <output>{percent}%</output>
          </span>
        </label>
      </div>
      {previewUrl("original", 1) && <div className="enh-preview">
        <figure><img src={previewUrl("original", 1)} alt={t("enhPreviewBefore")} /><figcaption>{t("enhPreviewBefore")}</figcaption></figure>
        <figure><img src={previewUrl(shown.id, shown.intensity)} alt={t("enhPreviewAfter")} /><figcaption>{selected ? presetName(selected, language) : t("enhPreviewAfter")} · {Math.round(shown.intensity * 100)}%</figcaption></figure>
        <label className="check small"><input type="checkbox" checked={source === "latest"} onChange={(e) => setSource(e.target.checked ? "latest" : "sample")} /> {t("enhPreviewLatest")}</label>
        {source === "sample" && <p className="muted small">{t("enhPreviewSample")}</p>}
      </div>}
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
