import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../../../shared/api";
import type { BootInfo, GuestSessionLook, ShootSnapshot } from "../../../shared/types";
import type { PreviewState } from "./GuestFinalPreview";
import { compositionUrl } from "./looks";

/**
 * The guest side of one session: which look it has and the composition waiting for approval.
 * Everything is keyed by session id (and revision), so an answer that arrives late can never be
 * shown to the next guest. The backend refuses such requests as well.
 */
export function useGuestReview(enabled: boolean, shoot: ShootSnapshot, boot: BootInfo | undefined,
  /** The frame was changed after the photos were taken: show the new composition even without a choice of look. */
  reframed = false) {
  const sessionId = enabled && ["COUNTDOWN", "CAPTURING", "REVIEW", "SAVING"].includes(shoot.state) ? shoot.sessionId : "";
  const [stored, setStored] = useState<GuestSessionLook | null>(null);
  const [draft, setDraft] = useState<{ sessionId: string; slots: number[]; attempt: number } | null>(null);
  const [preview, setPreview] = useState<PreviewState>({ kind: "loading" });
  const request = useRef(0);
  const view = stored && stored.sessionId === sessionId && stored.mode !== "operator_locked" ? stored : null;

  useEffect(() => {
    let live = true;
    setStored(null); setDraft(null);
    if (!sessionId) return;
    api.sessionEnhancement(sessionId).then((v) => { if (live && v) setStored(v); }).catch(() => { /* no guest choice for this session */ });
    return () => { live = false; };
  }, [sessionId]);

  // leaving the review (saved, cancelled, retaking) ends any pending approval
  useEffect(() => { if (shoot.state !== "REVIEW" && shoot.state !== "SAVING") setDraft(null); }, [shoot.state]);

  const revision = view?.revision ?? 0;
  const approving = (!!view || reframed) && !!draft && draft.sessionId === sessionId;
  useEffect(() => {
    if (!approving || !draft) return;
    const id = ++request.current;
    setPreview({ kind: "loading" });
    api.compositionPreview(draft.sessionId, revision, draft.slots)
      .then((p) => { if (request.current === id) setPreview({ kind: "ready", preview: p, url: compositionUrl(boot, draft.sessionId, p.key) }); })
      .catch(() => { if (request.current === id) setPreview({ kind: "failed" }); });
    return () => { request.current++; };
  }, [approving, draft, revision]); // eslint-disable-line react-hooks/exhaustive-deps

  const open = useCallback((slots: number[]) => { if (sessionId) { setPreview({ kind: "loading" }); setDraft({ sessionId, slots, attempt: 0 }); } }, [sessionId]);
  const close = useCallback(() => setDraft(null), []);
  const retry = useCallback(() => setDraft((d) => d && { ...d, attempt: d.attempt + 1 }), []);
  const setLook = useCallback(async (lookId: string) => {
    if (!view) return;
    const next = await api.setSessionLook(view.sessionId, lookId, view.revision);
    setPreview({ kind: "loading" });
    setStored((cur) => cur && cur.sessionId === next.sessionId ? next : cur);
  }, [view]);

  return { view, sessionId, revision, approving, preview, slots: draft?.slots ?? [], open, close, retry, setLook };
}
