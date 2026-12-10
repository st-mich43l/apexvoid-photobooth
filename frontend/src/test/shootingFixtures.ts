import type { NormRect, ShootingArea } from "../shared/types";

/** A shooting area as the backend answers it (internal/app/shooting_api.go): a 3:2 camera, windows keeping the middle 80 % by default. */
export const shootingArea = (o: { rect?: NormRect | null; frameId?: string; liveAspect?: number; rotate?: number; mirrored?: boolean; mode?: "single" | "common" | "none"; photoAreas?: NormRect[]; meaningful?: boolean; present?: boolean } = {}): ShootingArea => {
  const rect = o.rect === undefined ? { x: 0.1, y: 0, w: 0.8, h: 1 } : o.rect;
  const safe = rect ?? { x: 0, y: 0, w: 0, h: 0 };
  return {
    frameId: o.frameId ?? "four", frameName: "Four", variantId: "", revision: 1, dpi: 300, fromSession: true,
    camera: { present: o.present ?? true, id: "c", name: "C", driver: "mock", simulated: true, liveWidth: 640, liveHeight: 427, stillWidth: 1920, stillHeight: 1280, stillSource: "captured", mapping: "simulated", rotate: o.rotate ?? 0, mirrored: !!o.mirrored, fov: { x: 0, y: 0, w: 1, h: 1 }, adjustable: true },
    area: { sourceW: 1920, sourceH: 1280, slots: [], safe, mode: o.mode ?? "single", share: 1, meaningful: o.meaningful ?? true },
    photoAreas: o.photoAreas ?? [safe, safe, safe, safe], liveAspect: o.liveAspect ?? 1.5, guide: rect ? { rect, clipped: false } : null, warnings: [],
  };
};
