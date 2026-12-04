import { useCallback, useEffect, useRef, useState } from "react";
import { api, toAppError, type AppError } from "../../shared/api";
import { translate, type TranslationKey } from "../../shared/i18n";
import type { BeautySettings, BootInfo, EnhancementPreset, EnhancementSettings, Media, Settings } from "../../shared/types";

export const beautyDefaults = { enabled: false, profile: "off" as const, protectSkinColors: false, smoothing: 0, toneBalance: 0, illumination: 0, texturePreservation: 0, rednessCorrection: 0 };
export const beautyProfiles = {
  off: beautyDefaults,
  natural: { enabled: true, profile: "natural" as const, protectSkinColors: true, smoothing: .25, toneBalance: .20, illumination: .10, texturePreservation: .85, rednessCorrection: .15 },
  soft: { enabled: true, profile: "soft" as const, protectSkinColors: true, smoothing: .40, toneBalance: .30, illumination: .15, texturePreservation: .75, rednessCorrection: .20 },
  studio: { enabled: true, profile: "studio" as const, protectSkinColors: true, smoothing: .15, toneBalance: .25, illumination: .20, texturePreservation: .95, rednessCorrection: .15 },
} as const;
export const enhancementDefaults: EnhancementSettings = { enabled: false, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, allowGuestSelection: false, beauty: beautyDefaults };

/** The saved enhancement settings with any missing field filled (settings saved before PE-1 have none). */
export const enhancementOf = (s?: Pick<Settings, "enhancement"> | null): EnhancementSettings => ({ ...enhancementDefaults, ...s?.enhancement, beauty: { ...beautyDefaults, ...s?.enhancement?.beauty } });

/** A style's display name: built-ins are translated, custom names are shown as the operator typed them. */
export function presetName(p: EnhancementPreset, language?: string): string {
  return p.nameKey ? translate(language, p.nameKey as TranslationKey) : p.name || p.id;
}
export const presetDescription = (p: EnhancementPreset, language?: string): string =>
  p.descriptionKey ? translate(language, p.descriptionKey as TranslationKey) : "";

/** Runs a call so that even a synchronous throw becomes a rejection the caller's .catch handles. */
export const safely = async <T,>(f: () => Promise<T>): Promise<T> => f();

export type ListState = "loading" | "ready" | "error";

/** The style list with explicit loading, error and retry states (a failed load is shown, never swallowed). */
export function useEnhancementPresets() {
  const [presets, setPresets] = useState<EnhancementPreset[]>([]);
  const [state, setState] = useState<ListState>("loading");
  const [error, setError] = useState<AppError | null>(null);
  const run = useRef(0);
  const reload = useCallback(async () => {
    const id = ++run.current;
    setState("loading"); setError(null);
    try {
      const list = await api.enhancementPresets();
      if (run.current === id) { setPresets(list ?? []); setState("ready"); }
    } catch (e) {
      if (run.current === id) { setError(toAppError(e)); setState("error"); }
    }
  }, []);
  useEffect(() => { void reload(); return () => { run.current++; }; }, [reload]);
  return { presets, state, error, reload, setPresets };
}

/** What new sessions will use, resolved against the list: used by every indicator so they always agree. */
export interface ActiveStyle {
  enabled: boolean;
  /** the style the settings name; null while the list is unavailable */
  preset: EnhancementPreset | null;
  /** enabled, but the named style is not in a loaded list: new sessions fall back to Original */
  unavailable: boolean;
  percent: number;
  /** enabled and the style actually changes photos (not Original, not 0 %) */
  grading: boolean;
}
export function activeStyle(s: Pick<Settings, "enhancement"> | null | undefined, presets: EnhancementPreset[], loaded: boolean): ActiveStyle {
  const e = enhancementOf(s);
  const preset = presets.find((p) => p.id === e.defaultPresetId) ?? null;
  const percent = Math.round(Math.max(0, Math.min(1, e.defaultIntensity)) * 100);
  const unavailable = e.enabled && loaded && !preset;
  return { enabled: e.enabled, preset, unavailable, percent, grading: e.enabled && !unavailable && e.defaultPresetId !== "original" && percent > 0 };
}

export type PreviewSource = "sample" | "latest";

/** Loopback URL of a before/after preview (preset "original" is the unchanged source). */
export function previewUrl(boot: Pick<BootInfo, "mediaBase" | "mediaToken"> | undefined | null, o: { preset: string; intensity: number; width: number; source: PreviewSource; beauty?: BeautySettings; nonce?: number }): string {
  if (!boot?.mediaBase) return "";
  const b = o.beauty ?? beautyDefaults;
  const skin = new URLSearchParams({ beauty: b.profile, be: b.enabled ? "1" : "0", bp: b.protectSkinColors ? "1" : "0", bs: String(b.smoothing), bt: String(b.toneBalance), bi: String(b.illumination), bx: String(b.texturePreservation), br: String(b.rednessCorrection) });
  return `${boot.mediaBase}/enhance/preview?preset=${encodeURIComponent(o.preset)}&intensity=${o.intensity}&w=${o.width}&src=${o.source}&${skin.toString()}&t=${boot.mediaToken}${o.nonce ? `&r=${o.nonce}` : ""}`;
}

/** Previews use the newest real photo when the library has one, otherwise the synthetic sample scene. */
export function usePreviewSource() {
  const [source, setSource] = useState<PreviewSource>("sample");
  const [hasPhoto, setHasPhoto] = useState(false);
  useEffect(() => {
    let live = true;
    safely(() => api.listMedia("", 30, 0)).then((ms) => { if (live && ms.some((m) => m.kind === "photo" && m.status === "active")) { setHasPhoto(true); setSource("latest"); } }).catch(() => { /* the sample scene is always available */ });
    return () => { live = false; };
  }, []);
  return { source, setSource, hasPhoto };
}

/** What a composed image says about its enhancement (media.enhancement, written when it was rendered). */
export interface AppliedRecord { applied: boolean; presetId?: string; presetVersion?: number; intensity: number; fallback?: string; beautyProfile?: string; beautyApplied?: boolean; beautyFallback?: string; noFacePhotos?: number; skippedBeautyPhotos?: number; photos?: number }
export function appliedRecord(m: Pick<Media, "enhancement"> | null | undefined): AppliedRecord | null {
  if (!m?.enhancement) return null;
  try {
    const r = JSON.parse(m.enhancement) as Partial<AppliedRecord>;
    return { applied: !!r.applied, presetId: r.presetId, presetVersion: r.presetVersion, intensity: typeof r.intensity === "number" ? r.intensity : 0, fallback: r.fallback, beautyProfile: r.beautyProfile, beautyApplied: !!r.beautyApplied, beautyFallback: r.beautyFallback, noFacePhotos: r.noFacePhotos, skippedBeautyPhotos: r.skippedBeautyPhotos, photos: r.photos };
  } catch { return null; }
}
