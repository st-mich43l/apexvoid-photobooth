import { translate } from "./i18n";
import { useLocale } from "./locale";
import { useImageLifecycle } from "./useImageLifecycle";

/** Saved media with bounded recovery. Retry URLs are deterministic for a given attempt and never include URLs in diagnostics. */
export function MediaImage({ src, alt, className = "", diagnosticId, onStatus, revision, onDecoded, manualRetry = true }: {
  src: string; alt: string; className?: string; diagnosticId?: string; revision?: string;
  onStatus?: (ready: boolean) => void; onDecoded?: (width: number, height: number) => void; manualRetry?: boolean;
}) {
  const language = useLocale();
  // The loading lifecycle (layout-effect reset, complete-image check, request identity, bounded retries, timeout) is shared with
  // the enhancement previews in useImageLifecycle.
  const { state, imgProps, retry } = useImageLifecycle({
    src, revision, onStatus, onDecoded,
    // The identifier is a non-sensitive media ID; deliberately never log the URL/token or filesystem path.
    onFailed: (reason, attempt) => console.warn("saved media image failed", { mediaId: diagnosticId ?? "unknown", reason, attempt }),
  });
  return <span className={`media-image ${className}`} data-state={state}>
    <img {...imgProps} alt={alt} />
    {state !== "ready" && <span className="media-image-message" role={state === "failed" ? "alert" : "status"}>
      {state === "loading" ? translate(language, "loadingPhoto") : state === "retrying" ? translate(language, "preparingPhotos") : <>
        <span>{translate(language, "couldNotLoadPhoto")}</span>
        {manualRetry && <button type="button" onClick={retry}>{translate(language, "retry")}</button>}
      </>}
    </span>}
  </span>;
}
