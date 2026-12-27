import { useEffect, useState } from "react";

const query = "(prefers-reduced-motion: reduce)";

/** True while the system asks for less motion. A looping GIF is motion, so callers show a still picture instead. */
export function useReducedMotion(): boolean {
  const read = () => typeof window.matchMedia === "function" && window.matchMedia(query).matches;
  const [reduced, setReduced] = useState(read);
  useEffect(() => {
    const mq = typeof window.matchMedia === "function" ? window.matchMedia(query) : null;
    const f = () => setReduced(read());
    mq?.addEventListener?.("change", f);
    return () => mq?.removeEventListener?.("change", f);
  }, []);
  return reduced;
}
