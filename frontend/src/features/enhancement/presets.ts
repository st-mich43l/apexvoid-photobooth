import { useCallback, useEffect, useRef, useState } from "react";
import { api, toAppError, type AppError } from "../../shared/api";
import { translate, type TranslationKey } from "../../shared/i18n";
import type { BeautySettings, BootInfo, EnhancementPreset, EnhancementSettings, GuestPolicy, LivePreviewSettings, Media, Settings } from "../../shared/types";

export const beautyDefaults = { enabled: false, profile: "off" as const, protectSkinColors: false, smoothing: 0, toneBalance: 0, illumination: 0, texturePreservation: 0, rednessCorrection: 0 };
export const beautyProfiles = {
  off: beautyDefaults,
  natural: { enabled: true, profile: "natural" as const, protectSkinColors: true, smoothing: .25, toneBalance: .20, illumination: .10, texturePreservation: .85, rednessCorrection: .15 },
  soft: { enabled: true, profile: "soft" as const, protectSkinColors: true, smoothing: .40, toneBalance: .30, illumination: .15, texturePreservation: .75, rednessCorrection: .20 },
  studio: { enabled: true, profile: "studio" as const, protectSkinColors: true, smoothing: .15, toneBalance: .25, illumination: .20, texturePreservation: .95, rednessCorrection: .15 },
} as const;
export const guestPolicyDefaults: GuestPolicy = { mode: "operator_locked", looks: [], defaultLookId: "", allowOriginal: true, showEnhancedThumbnails: true, requirePreviews: false };
export const livePreviewDefaults: LivePreviewSettings = { enabled: false, mode: "color", quality: "balanced", adaptiveQuality: true, beauty: { allowInBooth: false, maxFaces: 2 } };
export const enhancementDefaults: EnhancementSettings = { enabled: false, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, beauty: beautyDefaults, guest: guestPolicyDefaults, live: livePreviewDefaults };

/** The saved enhancement settings with any missing field filled (settings saved before PE-1 have none). */
export const enhancementOf = (s?: Pick<Settings, "enhancement"> | null): EnhancementSettings => ({ ...enhancementDefaults, ...s?.enhancement, beauty: { ...beautyDefaults, ...s?.enhancement?.beauty }, guest: { ...guestPolicyDefaults, ...s?.enhancement?.guest }, live: { ...livePreviewDefaults, ...s?.enhancement?.live, beauty: { ...livePreviewDefaults.beauty, ...s?.enhancement?.live?.beauty } } });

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

export type BeautyProfileId = keyof typeof beautyProfiles;
const beautyFields = ["smoothing", "toneBalance", "illumination", "texturePreservation", "rednessCorrection"] as const;

/** Beauty is customized when its values no longer match the named profile (a slider was moved after choosing one). */
export function beautyIsCustomized(b: BeautySettings): boolean {
  const base = beautyProfiles[b.profile as BeautyProfileId];
  if (!base) return b.enabled;
  if (b.enabled !== base.enabled || b.protectSkinColors !== base.protectSkinColors) return true;
  return beautyFields.some((k) => Math.abs((b[k] ?? 0) - base[k]) > 0.0005);
}

/** What new sessions will use, resolved against the list: used by every indicator so they always agree. */
export interface ActiveStyle {
  /** the colour style switch */
  enabled: boolean;
  /** the style the settings name; null while the list is unavailable */
  preset: EnhancementPreset | null;
  /** enabled, but the named style is not in a loaded list: new sessions fall back to Original */
  unavailable: boolean;
  percent: number;
  /** enabled and the style actually changes photos (not Original, not 0 %) */
  grading: boolean;
  /** skin enhancement will be applied to new sessions (independent of the colour switch) */
  beauty: { enabled: boolean; profile: string; customized: boolean };
  /** anything at all will be applied to new sessions: colour grading, skin enhancement or both */
  active: boolean;
}
export function activeStyle(s: Pick<Settings, "enhancement"> | null | undefined, presets: EnhancementPreset[], loaded: boolean): ActiveStyle {
  const e = enhancementOf(s);
  const preset = presets.find((p) => p.id === e.defaultPresetId) ?? null;
  const percent = Math.round(Math.max(0, Math.min(1, e.defaultIntensity)) * 100);
  const unavailable = e.enabled && loaded && !preset;
  const grading = e.enabled && !unavailable && e.defaultPresetId !== "original" && percent > 0;
  const beauty = { enabled: e.beauty.enabled, profile: e.beauty.profile, customized: e.beauty.enabled && beautyIsCustomized(e.beauty) };
  return { enabled: e.enabled, preset, unavailable, percent, grading, beauty, active: grading || beauty.enabled };
}

/** A preview source is "sample" or one photo's media ID. "latest" is resolved once (resolveEnhancementSource), never sent per request. */
export type PreviewSource = string;

/** Loopback URL of a before/after preview (preset "original" is the unchanged source). */
export function previewUrl(boot: Pick<BootInfo, "mediaBase" | "mediaToken"> | undefined | null, o: { preset: string; intensity: number; width: number; source: PreviewSource; beauty?: BeautySettings; nonce?: number }): string {
  if (!boot?.mediaBase) return "";
  const b = o.beauty ?? beautyDefaults;
  const skin = new URLSearchParams({ beauty: b.profile, be: b.enabled ? "1" : "0", bp: b.protectSkinColors ? "1" : "0", bs: String(b.smoothing), bt: String(b.toneBalance), bi: String(b.illumination), bx: String(b.texturePreservation), br: String(b.rednessCorrection) });
  return `${boot.mediaBase}/enhance/preview?preset=${encodeURIComponent(o.preset)}&intensity=${o.intensity}&w=${o.width}&src=${o.source}&${skin.toString()}&t=${boot.mediaToken}${o.nonce ? `&r=${o.nonce}` : ""}`;
}

/**
 * Previews use one fixed source. "latest" is resolved to a media ID once (and again only when the operator asks), so a photo captured
 * while a preview is open never swaps the image under the comparison. `source` is "sample" or that media ID.
 */
export function usePreviewSource() {
  const [source, setSourceId] = useState<PreviewSource>("sample");
  const [hasPhoto, setHasPhoto] = useState(false);
  const [resolving, setResolving] = useState(true);
  const run = useRef(0);
  const resolveLatest = useCallback(async () => {
    const id = ++run.current;
    setResolving(true);
    try {
      const s = await safely(() => api.resolveEnhancementSource("latest"));
      if (run.current === id) { setHasPhoto(true); setSourceId(s.id); }
    } catch {
      // no photo in the library (or it could not be read): the sample scene is always available
      if (run.current === id) { setHasPhoto(false); setSourceId("sample"); }
    } finally {
      if (run.current === id) setResolving(false);
    }
  }, []);
  useEffect(() => { void resolveLatest(); return () => { run.current++; }; }, [resolveLatest]);
  /** "sample", "latest" (re-resolved now) or an explicit media ID (the PE-3.1 photo selector). */
  const setSource = useCallback((next: "sample" | "latest" | (string & {})) => {
    if (next === "latest") { void resolveLatest(); return; }
    run.current++; setResolving(false); setSourceId(next);
  }, [resolveLatest]);
  return { source, setSource, hasPhoto, resolving, isSample: source === "sample" };
}

/** Runtime readiness of skin enhancement, with an explicit retry (a failed check is shown and recoverable, never a dead control). */
export function useVisionStatus() {
  const [state, setState] = useState<"loading" | "ready" | "unavailable" | "error">("loading");
  const [message, setMessage] = useState("");
  const run = useRef(0);
  const check = useCallback(async () => {
    const id = ++run.current;
    setState("loading");
    try {
      const status = await safely(() => api.skinEnhancementStatus());
      if (run.current !== id) return;
      setState(status.state === "ready" ? "ready" : "unavailable"); setMessage(status.message ?? "");
    } catch {
      if (run.current === id) setState("error");
    }
  }, []);
  useEffect(() => { void check(); return () => { run.current++; }; }, [check]);
  return { state, message, check };
}

/** What a composed image says about its enhancement (media.enhancement, written when it was rendered). */
export interface AppliedRecord { applied: boolean; presetId?: string; presetVersion?: number; intensity: number; fallback?: string; beautyProfile?: string; beautyApplied?: boolean; beautyFallback?: string; noFacePhotos?: number; skippedBeautyPhotos?: number; photos?: number; compatibility?: string }
export function appliedRecord(m: Pick<Media, "enhancement"> | null | undefined): AppliedRecord | null {
  if (!m?.enhancement) return null;
  try {
    const r = JSON.parse(m.enhancement) as Partial<AppliedRecord>;
    return { applied: !!r.applied, presetId: r.presetId, presetVersion: r.presetVersion, intensity: typeof r.intensity === "number" ? r.intensity : 0, fallback: r.fallback, beautyProfile: r.beautyProfile, beautyApplied: !!r.beautyApplied, beautyFallback: r.beautyFallback, noFacePhotos: r.noFacePhotos, skippedBeautyPhotos: r.skippedBeautyPhotos, photos: r.photos, compatibility: r.compatibility };
  } catch { return null; }
}
