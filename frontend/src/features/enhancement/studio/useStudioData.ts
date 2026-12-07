import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "../../../app/state";
import { api, toAppError, type AppError } from "../../../shared/api";
import type { StudioAnalysis, VisionStatus } from "../../../shared/types";
import { safely } from "../presets";

export type RuntimeState = "loading" | "initializing" | "ready" | "unavailable" | "error";
const INIT_POLL_MS = 1500;

/** Skin-enhancement runtime state. "Check again" asks the backend to load it again, not just to repeat the last answer. */
export function useStudioRuntime() {
  const [status, setStatus] = useState<{ state: RuntimeState; message?: string; version?: string }>({ state: "loading" });
  const run = useRef(0);
  const read = useCallback(async (call: () => Promise<VisionStatus>) => {
    const id = ++run.current;
    try {
      const s = await safely(call);
      if (run.current === id) setStatus({ ...s, state: s.state === "disabled" ? "unavailable" : s.state });
    } catch {
      if (run.current === id) setStatus({ state: "error" });
    }
  }, []);
  useEffect(() => { void read(() => api.skinEnhancementStatus()); return () => { run.current++; }; }, [read]);
  useEffect(() => {
    if (status.state !== "initializing") return;
    const timer = window.setTimeout(() => { void read(() => api.skinEnhancementStatus()); }, INIT_POLL_MS);
    return () => window.clearTimeout(timer);
  }, [status, read]);
  const recheck = useCallback(() => { setStatus({ state: "initializing" }); return read(() => api.recheckSkinEnhancement()); }, [read]);
  return { ...status, recheck };
}

/** Whether booth guests pick their own look, in which case the studio's look does not reach their photos. */
export function useGuestChoice(): boolean {
  const { settings } = useApp();
  const policy = JSON.stringify(settings?.enhancement?.guest);
  const [on, setOn] = useState(false);
  useEffect(() => {
    let live = true;
    safely(() => api.guestOptions()).then((o) => { if (live) setOn(o.mode !== "operator_locked"); }).catch(() => { if (live) setOn(false); });
    return () => { live = false; };
  }, [policy]);
  return on;
}

/** Face geometry of the selected photo, read only when the operator asks for it (face detail or the inspector). */
export function useStudioAnalysis(source: string | null) {
  const { libraryVersion } = useApp();
  const [data, setData] = useState<StudioAnalysis | null>(null);
  const [error, setError] = useState<AppError | null>(null);
  const [loading, setLoading] = useState(false);
  const run = useRef(0);
  useEffect(() => { run.current++; setData(null); setError(null); setLoading(false); }, [source, libraryVersion]);
  const load = useCallback(async (): Promise<StudioAnalysis | null> => {
    if (!source) return null;
    const id = ++run.current;
    setLoading(true); setError(null);
    try {
      const a = await api.analyzeStudioSource(source);
      if (run.current !== id) return null;
      setData(a);
      return a;
    } catch (e) {
      if (run.current === id) setError(toAppError(e));
      return null;
    } finally {
      if (run.current === id) setLoading(false);
    }
  }, [source]);
  return { data, error, loading, load };
}
