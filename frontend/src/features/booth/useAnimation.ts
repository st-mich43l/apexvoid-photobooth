import { useEffect, useState } from "react";
import { api, on } from "../../shared/api";
import type { AnimationState } from "../../shared/types";

/** The boomerang GIF of the session on screen (GIF-1). Events carry the session they belong to, and one for any other
 *  session is ignored: a late "ready" from the previous guest must never appear on this guest's screen. A failure of
 *  any kind is "nothing to show" (the backend logs the reason); this hook never throws and never retries. */
export function useAnimation(sessionId: string, active: boolean): AnimationState | null {
  const [st, setSt] = useState<AnimationState | null>(null);
  useEffect(() => {
    setSt(null);
    if (!active || !sessionId) return;
    let alive = true;
    let heard = false;
    const off = on<AnimationState>("animation:state", (e) => {
      if (!alive || !e || e.sessionId !== sessionId) return;
      heard = true;
      setSt(e);
    });
    // an event that arrived before this screen opened is not lost: ask once for the current state (an event heard since is newer)
    Promise.resolve(api.animationStatus(sessionId)).then((e) => { if (alive && !heard && e && e.sessionId === sessionId) setSt(e); }).catch(() => {});
    return () => { alive = false; off(); };
  }, [sessionId, active]);
  return st;
}
