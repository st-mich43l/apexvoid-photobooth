import { useEffect, useState } from "react";
import { useApp } from "../../app/state";
import { api } from "../../shared/api";
import { translate, type TranslationKey } from "../../shared/i18n";
import { useImageLifecycle } from "../../shared/useImageLifecycle";
import { beautyIsCustomized, previewUrl, safely, type PreviewSource } from "./presets";
import type { BeautySettings } from "../../shared/types";

/** A preview render can take a few seconds (first skin analysis of a photo); one automatic retry, then the manual one. */
const PREVIEW_TIMEOUT_MS = 30_000;

type Why = "generic" | "photo" | "beauty" | "timeout";

/** After a preview has failed for good, ask the backend what is actually wrong (an <img> cannot see the HTTP status). */
function useFailureReason(failed: boolean, source: PreviewSource, beautyOn: boolean, timedOut: boolean): Why {
  const [why, setWhy] = useState<Why>("generic");
  useEffect(() => {
    if (!failed) { setWhy("generic"); return; }
    if (timedOut) { setWhy("timeout"); return; }
    let live = true;
    void (async () => {
      if (source !== "sample") {
        try { await safely(() => api.resolveEnhancementSource(source)); } catch { if (live) setWhy("photo"); return; }
      }
      if (beautyOn) {
        try {
          const status = await safely(() => api.skinEnhancementStatus());
          if (live && status.state !== "ready") setWhy("beauty");
        } catch { /* keep the generic message */ }
      }
    })();
    return () => { live = false; };
  }, [failed, source, beautyOn, timedOut]);
  return why;
}

/** One preview from the loopback renderer. Loading and failure are shown (with a retry), never a broken image. */
export function PreviewImage({ preset, intensity, width, source, alt, className = "", beauty, revision = 0 }: { preset: string; intensity: number; width: number; source: PreviewSource; alt: string; className?: string; beauty?: BeautySettings; /** bump to fetch again after the photo was edited */ revision?: number }) {
  const { boot, settings } = useApp();
  const t = (key: TranslationKey) => translate(settings?.language, key);
  const [nonce, setNonce] = useState(0);
  const [timedOut, setTimedOut] = useState(false);
  const url = previewUrl(boot, { preset, intensity, width, source, beauty, nonce: revision * 1000 + nonce });
  const { state, imgProps } = useImageLifecycle({
    src: url, automaticRetries: 1, retryDelaysMs: [600], timeoutMs: PREVIEW_TIMEOUT_MS,
    onFailed: (reason) => setTimedOut(reason === "load_timeout"),
  });
  const why = useFailureReason(state === "failed", source, !!beauty?.enabled, timedOut);
  if (!url) return null;
  const message = why === "photo" ? t("enhPreviewGone") : why === "beauty" ? t("enhPreviewBeautyDown") : why === "timeout" ? t("enhPreviewTimeout") : t("enhPreviewFailed");
  return (
    <span className={`enh-img ${className}`} data-state={state === "retrying" ? "loading" : state}>
      <img {...imgProps} alt={alt} />
      {(state === "loading" || state === "retrying") && <span className="enh-img-note" role="status"><span className="spinner" aria-hidden="true" /></span>}
      {state === "failed" && <span className="enh-img-note" role="alert"><span>{message}</span><button type="button" onClick={() => { setTimedOut(false); setNonce((n) => n + 1); }}>{t("tryAgain")}</button></span>}
    </span>
  );
}

const profileLabel = (t: (k: TranslationKey) => string, b: BeautySettings) => {
  const key = (`beauty${b.profile.charAt(0).toUpperCase()}${b.profile.slice(1)}`) as TranslationKey;
  const base = t(key);
  return beautyIsCustomized(b) ? `${base} (${t("beautyCustom").toLowerCase()})` : base;
};

/**
 * The same photo untouched, and with exactly what would be applied. The two sides are independent: Before is always the unenhanced
 * photo; After is the colour style (if any) plus skin enhancement (if any), including skin enhancement over the Original style.
 */
export function BeforeAfter({ preset, name, intensity, source, width = 480, beauty }: { preset: string; name: string; intensity: number; source: PreviewSource; width?: number; beauty?: BeautySettings }) {
  const { settings } = useApp();
  const t = (key: TranslationKey) => translate(settings?.language, key);
  const original = preset === "original";
  const beautyOn = !!beauty?.enabled;
  const parts = [original ? name : `${name} · ${Math.round(intensity * 100)}%`];
  if (beauty && beautyOn) parts.push(profileLabel(t, beauty));
  return (
    <div className="enh-preview">
      <figure><PreviewImage preset="original" intensity={1} width={width} source={source} alt={t("enhPreviewBefore")} /><figcaption>{t("enhPreviewBefore")}</figcaption></figure>
      <figure><PreviewImage preset={preset} intensity={intensity} width={width} source={source} alt={original && !beautyOn ? t("enhPreviewBefore") : t("enhPreviewAfter")} beauty={beauty} /><figcaption>{parts.join(" + ")}</figcaption></figure>
    </div>
  );
}
