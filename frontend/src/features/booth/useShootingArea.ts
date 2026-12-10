import { useEffect, useState } from "react";
import { api } from "../../shared/api";
import type { ShootingArea } from "../../shared/types";

/**
 * The backend's shooting area for the chosen frame. `key` names everything it depends on (session, camera, stream shape,
 * settings, photographs taken); a late answer for an earlier key is dropped, and an answer for another frame is never
 * shown. Absent while unknown, and the whole picture is shown then.
 */
export function useShootingArea(frameId: string, variantId: string, key: string): ShootingArea | undefined {
  const [area, setArea] = useState<ShootingArea>();
  useEffect(() => {
    let current = true;
    Promise.resolve()
      .then(() => api.shootingArea(frameId, variantId))
      .then((a) => { if (current) setArea(a ?? undefined); })
      .catch(() => { if (current) setArea(undefined); });
    return () => { current = false; };
  }, [frameId, variantId, key]);
  return area?.frameId === frameId ? area : undefined;
}
