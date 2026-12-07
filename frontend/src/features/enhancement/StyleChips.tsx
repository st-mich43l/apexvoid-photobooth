import { useEffect, useState } from "react";
import { api } from "../../shared/api";
import { useApp } from "../../app/state";
import { formatTranslation, translate } from "../../shared/i18n";
import type { EnhancementPreset, Media } from "../../shared/types";
import { activeStyle, appliedRecord, presetName, safely, useEnhancementPresets, type AppliedRecord } from "./presets";

/** Booth, before a session: the style new sessions will use (or that enhancement is off). Read from the saved settings, so it is what
 *  the next session will snapshot. Shown in the guest's language; no controls. */
export function PlannedStyleChip({ language }: { language?: string }) {
  const { settings } = useApp();
  const { presets, state } = useEnhancementPresets();
  const a = activeStyle(settings, presets, state === "ready");
  const t = (k: Parameters<typeof translate>[1]) => translate(language, k);
  let text: string;
  if (!a.grading) text = t("enhBoothStyleOriginal"); // off, Original, 0 %, or a style that is gone: the photos are used as captured
  else text = formatTranslation(language, "enhBoothStyle", { name: a.preset ? presetName(a.preset, language) : settings.enhancement?.defaultPresetId ?? "", percent: a.percent });
  const b = a.beauty;
  const profileKey = b?.profile === "natural" ? "beautyNatural" : b?.profile === "soft" ? "beautySoft" : b?.profile === "studio" ? "beautyStudio" : "beautyOff";
  const beautyText = b?.enabled ? formatTranslation(language, "beautyResultProfile", { profile: t(profileKey) }) : "";
  return <p className={`enh-chip${a.active ? " on" : ""}`} data-active={a.active} role="status">{beautyText ? `${text} · ${beautyText}` : text}</p>;
}

/** A re-made composition from an older session says so, rather than pass for a copy of the first one. */
const compatibilityNote: Record<string, Parameters<typeof translate>[1]> = {
  processing_version_differs: "esCompatVersion", processing_version_unrecorded: "esCompatUnrecorded", analysis_recipe_unrecorded: "esCompatRecipe",
};

/** What a composed image's record says, as text: the style and intensity applied, or that the style was not applied. null = no enhancement. */
export function useAppliedText(media: Pick<Media, "enhancement"> | null | undefined, language?: string, forGuest = false): { text: string; applied: boolean; detail?: string; note?: string } | null {
  const [presets, setPresets] = useState<EnhancementPreset[]>([]);
  const rec = appliedRecord(media);
  useEffect(() => {
    let live = true;
    if (rec?.applied) safely(() => api.enhancementPresets()).then((l) => { if (live) setPresets(l ?? []); }).catch(() => { /* the id is shown instead of a name */ });
    return () => { live = false; };
  }, [rec?.applied, rec?.presetId]);
  if (!rec) return null;
  const key = compatibilityNote[rec.compatibility ?? ""];
  const result = describe(rec, presets, language, forGuest);
  return key ? { ...result, note: translate(language, key) } : result;
}

function describe(rec: AppliedRecord, presets: EnhancementPreset[], language: string | undefined, forGuest: boolean): { text: string; applied: boolean; detail?: string } {
  if (rec.noFacePhotos && rec.photos && rec.noFacePhotos === rec.photos) {
    return { text: translate(language, "beautyNoFace"), applied: false, detail: rec.beautyFallback ? formatTranslation(language, "enhResultFallbackDetail", { reason: rec.beautyFallback }) : undefined };
  }
  if (rec.skippedBeautyPhotos && rec.photos && rec.skippedBeautyPhotos === rec.photos && rec.presetId === "original") {
    return { text: translate(language, "beautySkipped"), applied: false };
  }
  if (rec.beautyFallback) {
    return { text: translate(language, "beautyRuntimeFallback"), applied: rec.applied, detail: formatTranslation(language, "enhResultFallbackDetail", { reason: rec.beautyFallback }) };
  }
  if (!rec.applied || rec.presetId === "original") {
    if (rec.beautyApplied) return { text: formatTranslation(language, "beautyResultProfile", { profile: translate(language, `beauty${rec.beautyProfile?.[0]?.toUpperCase()}${rec.beautyProfile?.slice(1)}` as Parameters<typeof translate>[1]) }), applied: true };
    return { text: translate(language, "enhResultFallback"), applied: false, detail: rec.fallback ? formatTranslation(language, "enhResultFallbackDetail", { reason: rec.fallback }) : undefined };
  }
  const p = presets.find((x) => x.id === rec.presetId);
  // a guest who picked a look is never shown the operator's adjustment values
  const style = formatTranslation(language, forGuest ? "enhResultStyle" : "enhResultApplied", { name: p ? presetName(p, language) : rec.presetId ?? "", percent: Math.round(rec.intensity * 100) });
  return { text: rec.beautyApplied ? `${style} · ${formatTranslation(language, "beautyResultProfile", { profile: translate(language, `beauty${rec.beautyProfile?.[0]?.toUpperCase()}${rec.beautyProfile?.slice(1)}` as Parameters<typeof translate>[1]) })}` : style, applied: true };
}

/** The result screen: what was ACTUALLY applied to this composed image, from its persisted record. A fallback is reported as a fallback. */
export function AppliedStyle({ mediaId, language, forGuest }: { mediaId?: string; language?: string; forGuest?: boolean }) {
  const [media, setMedia] = useState<Pick<Media, "enhancement"> | null>(null);
  useEffect(() => {
    let live = true;
    setMedia(null);
    if (!mediaId) return;
    safely(() => api.getMedia(mediaId)).then((m) => { if (live) setMedia(m); }).catch(() => { /* no record: nothing is claimed */ });
    return () => { live = false; };
  }, [mediaId]);
  const r = useAppliedText(media, language, forGuest);
  if (!r) return null; // enhancement was not part of this session
  return <p className={`enh-chip ${r.applied ? "on" : "warn"}`} role="status" title={r.detail}>{r.text}</p>;
}
