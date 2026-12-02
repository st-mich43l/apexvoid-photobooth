import { useEffect, useState } from "react";
import { useApp } from "../../app/state";
import { translate, type TranslationKey } from "../../shared/i18n";
import { previewUrl, type PreviewSource } from "./presets";
import type { BeautySettings } from "../../shared/types";

/** One preview from the loopback renderer. Loading and failure are shown (with a retry), never a broken image. */
export function PreviewImage({ preset, intensity, width, source, alt, className = "", beauty }: { preset: string; intensity: number; width: number; source: PreviewSource; alt: string; className?: string; beauty?: BeautySettings }) {
  const { boot, settings } = useApp();
  const t = (key: TranslationKey) => translate(settings?.language, key);
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading");
  const [nonce, setNonce] = useState(0);
  const url = previewUrl(boot, { preset, intensity, width, source, beauty, nonce });
  useEffect(() => { setState("loading"); }, [url]);
  if (!url) return null;
  return (
    <span className={`enh-img ${className}`} data-state={state}>
      <img src={url} alt={alt} onLoad={() => setState("ready")} onError={() => setState("failed")} draggable={false} />
      {state === "loading" && <span className="enh-img-note" role="status"><span className="spinner" aria-hidden="true" /></span>}
      {state === "failed" && <span className="enh-img-note" role="alert"><span>{t("enhPreviewFailed")}</span><button type="button" onClick={() => setNonce((n) => n + 1)}>{t("tryAgain")}</button></span>}
    </span>
  );
}

/** The same photo untouched and with a style. */
export function BeforeAfter({ preset, name, intensity, source, width = 480, beauty }: { preset: string; name: string; intensity: number; source: PreviewSource; width?: number; beauty?: BeautySettings }) {
  const { settings } = useApp();
  const t = (key: TranslationKey) => translate(settings?.language, key);
  const original = preset === "original";
  return (
    <div className="enh-preview">
      <figure><PreviewImage preset="original" intensity={1} width={width} source={source} alt={t("enhPreviewBefore")} /><figcaption>{t("enhPreviewBefore")}</figcaption></figure>
      <figure><PreviewImage preset={preset} intensity={intensity} width={width} source={source} alt={original ? t("enhPreviewBefore") : t("enhPreviewAfter")} beauty={original ? undefined : beauty} /><figcaption>{name}{original ? "" : ` · ${Math.round(intensity * 100)}%`}{!original && beauty?.enabled ? ` + ${beauty.profile}` : ""}</figcaption></figure>
    </div>
  );
}
