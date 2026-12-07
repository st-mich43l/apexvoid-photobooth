import { formatTranslation, translate, type TranslationKey } from "../../../shared/i18n";
import type { BootInfo, GuestLook } from "../../../shared/types";

type Boot = Pick<BootInfo, "mediaBase" | "mediaToken"> | undefined | null;

const skinKeys: Record<string, TranslationKey> = { natural: "beautyNatural", soft: "beautySoft", studio: "beautyStudio" };
const styleName = (l: GuestLook, language?: string) => l.styleNameKey ? translate(language, l.styleNameKey as TranslationKey) : l.styleName || l.presetId;

/** The look's name: the operator's own label, or the colour style's name (a skin-only look is named after its skin setting). */
export function lookName(l: GuestLook, language?: string): string {
  if (l.name) return l.name;
  if (l.id === "original") return translate(language, "vibeOriginal");
  if (l.presetId === "original" && skinKeys[l.beauty]) return formatTranslation(language, "vibeSkin", { profile: translate(language, skinKeys[l.beauty]) });
  return styleName(l, language);
}

/** One short line under the name. */
export function lookHint(l: GuestLook, language?: string): string {
  if (l.id === "original") return translate(language, "vibeOriginalHint");
  if (l.limited) return translate(language, "vibeColorOnly");
  const parts = [];
  if (l.name && l.presetId !== "original") parts.push(styleName(l, language));
  if (skinKeys[l.beauty] && (l.name || l.presetId !== "original")) parts.push(formatTranslation(language, "vibeSkin", { profile: translate(language, skinKeys[l.beauty]) }));
  return parts.join(" · ");
}

const withToken = (boot: Boot, path: string, params: Record<string, string>) =>
  boot?.mediaBase ? `${boot.mediaBase}${path}?${new URLSearchParams({ ...params, t: boot.mediaToken }).toString()}` : "";

/** The sample picture with one look. `sessionId` uses that session's frozen looks. */
export const lookCardUrl = (boot: Boot, lookId: string, sample: string, sessionId = "") =>
  withToken(boot, "/guest/card", { look: lookId, w: "480", s: sample, ...(sessionId ? { session: sessionId } : {}) });
/** One photo of the session on screen with its current look. */
export const guestPhotoUrl = (boot: Boot, sessionId: string, mediaId: string, revision: number) =>
  withToken(boot, "/guest/photo", { session: sessionId, media: mediaId, rev: String(revision), w: "480" });
export const compositionUrl = (boot: Boot, sessionId: string, key: string) =>
  withToken(boot, "/guest/composition", { session: sessionId, key });
