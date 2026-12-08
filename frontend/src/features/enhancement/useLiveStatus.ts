import { useEffect, useState } from "react";
import { api } from "../../shared/api";
import type { LiveStatus } from "../../shared/types";

/** What the live style is doing, asked every `every` ms while `active`. null until known (or when it cannot be asked). */
export function useLiveStatus(active: boolean, every = 2000): LiveStatus | null {
  const [status, setStatus] = useState<LiveStatus | null>(null);
  useEffect(() => {
    if (!active) { setStatus(null); return; }
    let alive = true;
    const ask = () => api.liveStatus().then((s) => { if (alive) setStatus(s ?? null); }).catch(() => { if (alive) setStatus(null); });
    void ask();
    const id = window.setInterval(ask, every);
    return () => { alive = false; window.clearInterval(id); };
  }, [active, every]);
  return status;
}
