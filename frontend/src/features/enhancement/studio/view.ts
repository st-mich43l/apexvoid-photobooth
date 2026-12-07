/**
 * Zoom and pan, independent of the picture's resolution: `zoom` is relative to "fit" and (x, y) is the point of the picture
 * (0..1) held at the centre of a pane. Both comparison panes use one View, so they always show the same part of the photo,
 * and a sharper render can replace a preview without the view moving.
 */
export interface View { zoom: number; x: number; y: number }
export interface Size { w: number; h: number }
export interface Box { left: number; top: number; width: number; height: number }

export const FIT: View = { zoom: 1, x: 0.5, y: 0.5 };
export const MAX_ZOOM = 16;

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

/** The picture's size when it fits the pane whole. */
export function fitSize(pane: Size, image: Size): Size {
  if (!pane.w || !pane.h || !image.w || !image.h) return { w: 0, h: 0 };
  const scale = Math.min(pane.w / image.w, pane.h / image.h);
  return { w: image.w * scale, h: image.h * scale };
}

/** Where the picture sits inside the pane. A side smaller than the pane is centred; a larger one never leaves a gap. */
export function place(view: View, pane: Size, image: Size): Box {
  const fit = fitSize(pane, image);
  const width = fit.w * view.zoom, height = fit.h * view.zoom;
  const offset = (paneSide: number, side: number, at: number) => side <= paneSide ? (paneSide - side) / 2 : clamp(paneSide / 2 - at * side, paneSide - side, 0);
  return { left: offset(pane.w, width, view.x), top: offset(pane.h, height, view.y), width, height };
}

/** Keeps the centre inside the range that place() can actually show, so panning back responds at once. */
export function settle(view: View, pane: Size, image: Size): View {
  const zoom = clamp(view.zoom, 1, MAX_ZOOM);
  const box = place({ ...view, zoom }, pane, image);
  if (!box.width || !box.height) return { ...view, zoom };
  const at = (paneSide: number, side: number, offset: number) => side <= paneSide ? 0.5 : (paneSide / 2 - offset) / side;
  return { zoom, x: at(pane.w, box.width, box.left), y: at(pane.h, box.height, box.top) };
}

export function panBy(view: View, pane: Size, image: Size, dx: number, dy: number): View {
  const box = place(view, pane, image);
  if (!box.width || !box.height) return view;
  return settle({ zoom: view.zoom, x: view.x - dx / box.width, y: view.y - dy / box.height }, pane, image);
}

/** Zooms keeping the picture point under (px, py) where it is. */
export function zoomAt(view: View, pane: Size, image: Size, factor: number, px = pane.w / 2, py = pane.h / 2): View {
  const before = place(view, pane, image);
  const zoom = clamp(view.zoom * factor, 1, MAX_ZOOM);
  if (!before.width || !before.height) return { ...view, zoom };
  const ix = (px - before.left) / before.width, iy = (py - before.top) / before.height;
  const fit = fitSize(pane, image);
  return settle({ zoom, x: ix + (pane.w / 2 - px) / (fit.w * zoom), y: iy + (pane.h / 2 - py) / (fit.h * zoom) }, pane, image);
}

/** The zoom at which one pixel of the rendered picture covers one pixel of the screen. */
export function actualPixels(view: View, pane: Size, image: Size, devicePixelRatio = 1): View {
  const fit = fitSize(pane, image);
  if (!fit.w) return view;
  return settle({ ...view, zoom: image.w / (fit.w * (devicePixelRatio || 1)) }, pane, image);
}

/** Frames a face (relative coordinates) with some room around it. */
export function focusOn(face: { x: number; y: number; w: number; h: number }, pane: Size, image: Size): View {
  const fit = fitSize(pane, image);
  if (!fit.w || !face.w || !face.h) return FIT;
  const zoom = Math.min(pane.w / (face.w * fit.w), pane.h / (face.h * fit.h)) * 0.7;
  return settle({ zoom, x: face.x + face.w / 2, y: face.y + face.h / 2 }, pane, image);
}
