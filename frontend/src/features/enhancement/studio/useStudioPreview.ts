import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "../../../app/state";
import { api, toAppError, AppError } from "../../../shared/api";
import type { StudioLook, StudioPreview } from "../../../shared/types";
import { preload } from "./preload";

export const DRAG_WIDTH = 480;
export const PREVIEW_WIDTH = 1280;
const DRAG_DELAY_MS = 80;
const SETTLE_DELAY_MS = 150;

/** The backend keeps the newest sequence number for the life of the app, so numbering must never restart. */
let sequence = Date.now();

export interface Shown { preview: StudioPreview; before: string; after: string; key: string }

/**
 * The comparison for the current draft, rendered by the real engine.
 *  - while a slider is being dragged: small renders, one at a time (the next starts when the last returns);
 *  - when it is released, and for every other change: one larger render, which replaces anything still running;
 *  - an answer is shown only if it is still the newest request, and only once both of its images have loaded;
 *  - a new source clears the comparison at once, so one photo is never described with another's details.
 */
export function useStudioPreview(source: string | null, look: StudioLook, { dragging, full }: { dragging: boolean; full: boolean }) {
  const { boot, libraryVersion } = useApp();
  const [shown, setShown] = useState<Shown | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<AppError | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [analysed, setAnalysed] = useState("");
  const newest = useRef(0);
  const inFlight = useRef(0);
  const [free, setFree] = useState(0); // bumps when a request finishes, so a waiting drag request can start

  const width = full ? 0 : dragging ? DRAG_WIDTH : PREVIEW_WIDTH;
  const lookKey = JSON.stringify(look);
  const wanted = source ? `${source}|${lookKey}|${width}|${libraryVersion}|${attempt}` : "";
  const current = useRef(wanted);
  current.current = wanted;
  const requested = useRef("");

  const url = useCallback((key: string) => `${boot.mediaBase}/enhance/result?key=${key}&t=${boot.mediaToken}`, [boot]);

  useEffect(() => { setShown((s) => (s && s.preview.source !== source ? null : s)); setError(null); }, [source]);

  useEffect(() => {
    if (!source || requested.current === wanted) return;
    if (dragging && inFlight.current > 0) return; // `free` brings us back
    const timer = window.setTimeout(async () => {
      requested.current = wanted;
      const seq = ++sequence;
      newest.current = seq;
      inFlight.current++;
      setBusy(true); setError(null);
      const stale = () => newest.current !== seq;
      try {
        for (let tries = 0; ; tries++) {
          const preview = await api.renderStudioPreview({ source, look, width, seq });
          if (stale() || preview.superseded) return;
          const next: Shown = { preview, before: url(preview.beforeKey), after: url(preview.afterKey), key: wanted };
          try {
            await preload([next.before, next.after]);
          } catch (e) {
            if (tries === 0 && !stale()) continue; // pushed out of the cache before it could be fetched: render again
            throw new AppError("The preview image could not be loaded.", "Try again.", "preview_load");
          }
          if (stale()) return;
          setShown(next);
          if (preview.faces >= 0) setAnalysed(preview.source);
          return;
        }
      } catch (e) {
        if (!stale()) { setError(toAppError(e)); setShown(null); }
      } finally {
        inFlight.current--;
        if (!stale()) setBusy(false);
        setFree((n) => n + 1);
      }
    }, dragging ? DRAG_DELAY_MS : SETTLE_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [wanted, dragging, free]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => () => { newest.current = -1; }, []);

  const pending = !!source && (!shown || shown.key !== current.current) && !error;
  return {
    shown, error, busy: busy || pending,
    /** what is on screen was made from other settings than the current ones */
    stale: !!shown && shown.key !== wanted,
    /** the first render of a photo with skin enhancement includes finding faces */
    analysing: (busy || pending) && look.beauty.enabled && analysed !== source,
    retry: () => { requested.current = ""; setAttempt((n) => n + 1); },
  };
}
