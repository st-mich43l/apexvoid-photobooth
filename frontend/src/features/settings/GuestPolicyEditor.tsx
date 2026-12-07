import { useEffect, useRef, useState } from "react";
import { api } from "../../shared/api";
import { formatTranslation, translate, type TranslationKey } from "../../shared/i18n";
import { ErrorNote, useAction } from "../../shared/ui";
import type { EnhancementPreset, GuestLookSetting, GuestMode, GuestPolicy } from "../../shared/types";
import { presetName, safely } from "../enhancement/presets";

export const MAX_GUEST_LOOKS = 12;
const newLookId = () => `look-${Date.now().toString(36)}-${Math.floor(Math.random() * 1e6).toString(36)}`;

/** Operator policy: whether booth guests choose a look, and which looks they may choose. */
export function GuestPolicyEditor({ value, onChange, presets, language, skinReady, fileToBase64 }:
  { value: GuestPolicy; onChange: (v: GuestPolicy) => void; presets: EnhancementPreset[]; language?: string; skinReady: boolean; fileToBase64: (f: File) => Promise<string> }) {
  const t = (k: TranslationKey) => translate(language, k);
  const set = (patch: Partial<GuestPolicy>) => onChange({ ...value, ...patch });
  const looks = value.looks ?? [];
  const setLook = (id: string, patch: Partial<GuestLookSetting>) => set({ looks: looks.map((l) => l.id === id ? { ...l, ...patch } : l) });
  const label = (l: GuestLookSetting, i: number) => l.name.trim() || formatTranslation(language, "guestLookNumber", { number: i + 1 });
  const styles = presets.filter((p) => p.id !== "original");
  const add = () => {
    const first = styles.find((p) => !looks.some((l) => l.presetId === p.id)) ?? styles[0];
    set({ looks: [...looks, { id: newLookId(), name: "", presetId: first?.id ?? "original", intensity: first?.defaultIntensity ?? 0.8, beauty: "off" }] });
  };

  const [sample, setSample] = useState("illustration");
  const file = useRef<HTMLInputElement>(null);
  const act = useAction();
  const refresh = () => safely(() => api.guestSampleStatus()).then((s) => setSample(s || "illustration")).catch(() => { /* shown as the drawing */ });
  useEffect(() => { void refresh(); }, []);
  const hasPortrait = sample.startsWith("portrait");

  return (
    <fieldset className="form guest-policy"><legend>{t("guestPolicyTitle")}</legend>
      <p className="muted small">{t("guestPolicyIntro")}</p>
      <label>{t("guestMode")}
        <select aria-label={t("guestMode")} value={value.mode} onChange={(e) => set({ mode: e.target.value as GuestMode })}>
          <option value="operator_locked">{t("guestModeLocked")}</option>
          <option value="guest_selection">{t("guestModeSelection")}</option>
          <option value="guest_flexible">{t("guestModeFlexible")}</option>
        </select>
      </label>
      {value.mode !== "operator_locked" && <>
        <div className="guest-looks" role="group" aria-label={t("guestLooks")}>
          <strong>{t("guestLooks")}</strong>
          {looks.length === 0 && <p className="warn-text small">{t("guestNoLooks")}</p>}
          {looks.map((l, i) => (
            <div className="guest-look-row" key={l.id} data-look={l.id}>
              <label>{t("guestLookName")}<input value={l.name} maxLength={40} placeholder={label(l, i)} onChange={(e) => setLook(l.id, { name: e.target.value })} /></label>
              <label>{t("guestLookStyle")}
                <select value={l.presetId} onChange={(e) => setLook(l.id, { presetId: e.target.value, intensity: presets.find((p) => p.id === e.target.value)?.defaultIntensity ?? l.intensity })}>
                  {!presets.some((p) => p.id === l.presetId) && <option value={l.presetId}>{l.presetId}</option>}
                  {presets.map((p) => <option key={p.id} value={p.id}>{presetName(p, language)}</option>)}
                </select>
              </label>
              <label>{t("enhIntensity")}
                <span className="enh-range"><input type="range" min={0} max={100} step={5} value={Math.round(l.intensity * 100)} disabled={l.presetId === "original"}
                  onChange={(e) => setLook(l.id, { intensity: Number(e.target.value) / 100 })} /><output>{Math.round(l.intensity * 100)}%</output></span>
              </label>
              <label>{t("guestLookSkin")}
                <select value={l.beauty} onChange={(e) => setLook(l.id, { beauty: e.target.value as GuestLookSetting["beauty"] })}>
                  <option value="off">{t("beautyOff")}</option><option value="natural">{t("beautyNatural")}</option><option value="soft">{t("beautySoft")}</option><option value="studio">{t("beautyStudio")}</option>
                </select>
              </label>
              <button type="button" className="danger" aria-label={formatTranslation(language, "guestRemoveLook", { name: label(l, i) })}
                onClick={() => set({ looks: looks.filter((x) => x.id !== l.id), defaultLookId: value.defaultLookId === l.id ? "" : value.defaultLookId })}>×</button>
            </div>
          ))}
          <button type="button" disabled={looks.length >= MAX_GUEST_LOOKS || presets.length === 0} onClick={add}>{t("guestAddLook")}</button>
        </div>
        {!skinReady && looks.some((l) => l.beauty !== "off") && <p className="warn-text small" role="alert">{t("guestSkinUnavailable")}</p>}
        <label className="check"><input type="checkbox" checked={value.allowOriginal} onChange={(e) => set({ allowOriginal: e.target.checked, defaultLookId: !e.target.checked && value.defaultLookId === "original" ? "" : value.defaultLookId })} /> {t("guestAllowOriginal")}</label>
        <label>{t("guestDefaultLook")}
          <select aria-label={t("guestDefaultLook")} value={value.defaultLookId} onChange={(e) => set({ defaultLookId: e.target.value })}>
            <option value="">{t("guestDefaultFirst")}</option>
            {value.allowOriginal && <option value="original">{t("vibeOriginal")}</option>}
            {looks.map((l, i) => <option key={l.id} value={l.id}>{label(l, i)}</option>)}
          </select>
        </label>
        <label className="check"><input type="checkbox" checked={value.showEnhancedThumbnails} onChange={(e) => set({ showEnhancedThumbnails: e.target.checked })} /> {t("guestThumbnails")}</label>
        <label className="check"><input type="checkbox" checked={value.requirePreviews} onChange={(e) => set({ requirePreviews: e.target.checked })} /> {t("guestRequirePreviews")}</label>
        <p className="muted small">{t("guestRequirePreviewsHint")}</p>
        <div className="guest-sample">
          <strong>{t("guestSample")}</strong>
          <p className="muted small">{hasPortrait ? t("guestSamplePortrait") : t("guestSampleIllustration")}</p>
          <ErrorNote error={act.error} onClose={act.clear} />
          <div className="row tight">
            <button type="button" disabled={act.busy} onClick={() => file.current?.click()}>{t("guestSampleImport")}</button>
            {hasPortrait && <button type="button" disabled={act.busy} onClick={() => act.run(async () => { await api.removeGuestSample(); await refresh(); })}>{t("guestSampleRemove")}</button>}
          </div>
          <input ref={file} type="file" accept="image/jpeg,image/png" hidden aria-hidden="true" onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f) void act.run(async () => { await api.importGuestSample(await fileToBase64(f)); await refresh(); });
          }} />
          <p className="muted small">{t("guestSampleConsent")}</p>
        </div>
      </>}
    </fieldset>
  );
}
