import type { BeautySettings, Settings, StudioLook } from "../../../shared/types";
import { enhancementOf } from "../presets";

export const lookOf = (s?: Pick<Settings, "enhancement"> | null): StudioLook => {
  const e = enhancementOf(s);
  return { enabled: e.enabled, defaultPresetId: e.defaultPresetId, defaultIntensity: e.defaultIntensity, beauty: e.beauty };
};

const beautyNumbers = ["smoothing", "toneBalance", "illumination", "texturePreservation", "rednessCorrection"] as const;
const near = (a: number, b: number) => Math.abs(a - b) < 1e-6;
const sameBeauty = (a: BeautySettings, b: BeautySettings) => a.enabled === b.enabled && a.profile === b.profile && a.protectSkinColors === b.protectSkinColors && beautyNumbers.every((k) => near(a[k], b[k]));

export const sameLook = (a: StudioLook, b: StudioLook) => a.enabled === b.enabled && a.defaultPresetId === b.defaultPresetId && near(a.defaultIntensity, b.defaultIntensity) && sameBeauty(a.beauty, b.beauty);
