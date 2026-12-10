import type { CSSProperties } from "react";
import type { NormRect, ShootingArea } from "../../shared/types";

/**
 * Drawing the shooting area. There are no crop rules here: the backend computes every rectangle from the session's frame
 * with the compositor's own crop function (internal/templates/shooting.go), and this file only turns those fractions into
 * CSS.
 */

/** Position of a fraction rectangle inside its picture. */
export const rectStyle = (r: NormRect): CSSProperties => ({ left: `${r.x * 100}%`, top: `${r.y * 100}%`, width: `${r.w * 100}%`, height: `${r.h * 100}%` });

/** Two shapes are the same shape within the rounding of preview sizes (the tolerance the backend uses). */
export const sameShape = (a: number, b: number) => a > 0 && b > 0 && Math.abs(a / b - 1) <= 0.02;

/**
 * The live picture's <img> turned by a quarter turn inside a box that already has the turned shape (`aspect` = displayed
 * width / height), then mirrored. Without a turn there is nothing to set: the default fit and mirroring apply.
 */
export function turnedStyle(rotate: number, aspect: number, mirrored: boolean): CSSProperties | undefined {
  if (!rotate) return undefined;
  const quarter = rotate === 90 || rotate === 270;
  return {
    position: "absolute", left: "50%", top: "50%", maxWidth: "none", maxHeight: "none", objectFit: "fill",
    width: quarter ? `${100 / aspect}%` : "100%", height: quarter ? `${100 * aspect}%` : "100%",
    transform: `translate(-50%, -50%)${mirrored ? " scaleX(-1)" : ""} rotate(${rotate}deg)`,
  };
}

/** The part of a candidate photograph that will be visible: of the window it is chosen for, or of every window. */
export function candidateArea(area: ShootingArea | undefined, order: number): NormRect | undefined {
  if (!area) return undefined;
  const r = order > 0 ? area.photoAreas[order - 1] : area.area.meaningful ? area.area.safe : undefined;
  return r && r.w > 0 && r.h > 0 && (r.w < 0.999 || r.h < 0.999) ? r : undefined;
}
