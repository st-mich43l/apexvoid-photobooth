import { useEffect, useLayoutEffect, useRef, useState, type SyntheticEvent } from "react";

export type ImageState = "loading" | "ready" | "retrying" | "failed";
export type ImageFailure = "image_error" | "load_timeout" | "decode_dimensions";

export interface ImageLifecycleOptions {
  /** the image URL; a change cancels the previous request and starts a fresh one */
  src: string;
  /** a change reloads even when src is unchanged */
  revision?: string;
  /** automatic retries after a failure before the manual retry is offered */
  automaticRetries?: number;
  /** delays before automatic retry 1, 2, … (the last value repeats) */
  retryDelaysMs?: readonly number[];
  /** a load that has not finished after this long counts as failed */
  timeoutMs?: number;
  onStatus?: (ready: boolean) => void;
  onDecoded?: (width: number, height: number) => void;
  /** called once per exhausted failure sequence, for diagnostics */
  onFailed?: (reason: ImageFailure, attempt: number) => void;
}

/**
 * The one image-loading lifecycle used by saved media and by enhancement
 * previews. Guarantees:
 *  - correct initial state: a reset happens in the same commit that sets a new
 *    src (layout effect), and an image the browser already completed is accepted
 *    at once (a cached loopback response can fire `load` before any passive
 *    effect would have run);
 *  - request identity: load/error events from a src that is no longer current
 *    are ignored, so a slow older response can never mark a newer request ready
 *    or failed;
 *  - decoded-dimension validation: zero-sized decodes are failures;
 *  - bounded retries with back-off, then an explicit failed state and a manual
 *    retry that starts a fresh sequence;
 *  - a load timeout;
 *  - cancellation: every timer is cleared when the source changes or the
 *    component unmounts.
 */
export function useImageLifecycle(o: ImageLifecycleOptions) {
  const { src, revision, automaticRetries = 2, retryDelaysMs = [500, 1400], timeoutMs = 10000 } = o;
  const [attempt, setAttempt] = useState(0);
  const [failures, setFailures] = useState(0);
  const [state, setState] = useState<ImageState>("loading");
  const retryTimer = useRef<number | undefined>(undefined);
  const loadTimer = useRef<number | undefined>(undefined);
  const status = useRef(o.onStatus); status.current = o.onStatus;
  const decoded = useRef(o.onDecoded); decoded.current = o.onDecoded;
  const failed = useRef(o.onFailed); failed.current = o.onFailed;
  const img = useRef<HTMLImageElement>(null);
  const retrySrc = attempt === 0 ? src : `${src}${src.includes("?") ? "&" : "?"}retry=${attempt}`;
  const current = useRef(retrySrc); current.current = retrySrc;

  const clearTimers = () => { window.clearTimeout(retryTimer.current); window.clearTimeout(loadTimer.current); };
  const ready = (image: HTMLImageElement) => {
    clearTimers();
    setState("ready"); status.current?.(true); decoded.current?.(image.naturalWidth, image.naturalHeight);
  };
  const isCurrent = (image: HTMLImageElement) => image.getAttribute("src") === current.current;

  useLayoutEffect(() => {
    clearTimers();
    setAttempt(0); setFailures(0); setState("loading");
    const image = img.current;
    if (image && image.getAttribute("src") === src && image.complete && image.naturalWidth > 0 && image.naturalHeight > 0) ready(image);
    return clearTimers;
  }, [src, revision]); // eslint-disable-line react-hooks/exhaustive-deps

  const fail = (reason: ImageFailure) => {
    window.clearTimeout(loadTimer.current);
    if (failures < automaticRetries) {
      const delay = retryDelaysMs[Math.min(failures, retryDelaysMs.length - 1)] ?? 500;
      setFailures((n) => n + 1);
      setState("retrying");
      retryTimer.current = window.setTimeout(() => { setState("loading"); setAttempt((n) => n + 1); }, delay);
      return;
    }
    setState("failed"); status.current?.(false);
    failed.current?.(reason, attempt + 1);
  };

  useEffect(() => {
    if (state !== "loading") return;
    loadTimer.current = window.setTimeout(() => fail("load_timeout"), timeoutMs);
    return () => window.clearTimeout(loadTimer.current);
  }, [retrySrc, state]); // eslint-disable-line react-hooks/exhaustive-deps

  const retry = () => { window.clearTimeout(retryTimer.current); setFailures(0); setState("loading"); setAttempt((n) => n + 1); };

  const imgProps = {
    ref: img,
    src: retrySrc,
    decoding: "async" as const,
    draggable: false,
    onLoad: (event: SyntheticEvent<HTMLImageElement>) => {
      const image = event.currentTarget;
      if (!isCurrent(image)) return;
      if (!image.naturalWidth || !image.naturalHeight) { fail("decode_dimensions"); return; }
      ready(image);
    },
    onError: (event: SyntheticEvent<HTMLImageElement>) => { if (isCurrent(event.currentTarget)) fail("image_error"); },
  };
  return { state, imgProps, retry, attempt };
}
