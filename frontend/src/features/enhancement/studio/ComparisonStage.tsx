import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import { useT } from "../../../app/state";
import type { StudioFace } from "../../../shared/types";
import type { Shown } from "./useStudioPreview";
import { FIT, panBy, place, zoomAt, type Size, type View } from "./view";

export type Mode = "split" | "side" | "enhanced" | "original";
export interface Overlays { faces?: StudioFace[]; mask?: string; protectedAreas?: string }

/** The comparison canvas. Every pane takes the same View, so zoom and pan stay in step. The pictures are the backend's renders;
 *  nothing is simulated with CSS filters. */
export function ComparisonStage({ shown, mode, view, onView, split, onSplit, overlays, onPane, children }: {
  shown: Shown | null; mode: Mode; view: View; onView: (v: View) => void; split: number; onSplit: (v: number) => void;
  overlays: Overlays; onPane: (s: Size) => void; children?: ReactNode;
}) {
  const { t } = useT();
  const stage = useRef<HTMLDivElement>(null);
  const [pane, setPane] = useState<Size>({ w: 0, h: 0 });
  const image: Size = { w: shown?.preview.width ?? 0, h: shown?.preview.height ?? 0 };
  const box = place(view, pane, image);
  const live = useRef({ view, pane, image, onView });
  live.current = { view, pane, image, onView };

  // every pane is the same size, so measuring the first is enough
  useEffect(() => {
    const el = stage.current?.querySelector<HTMLElement>(".es-pane");
    if (!el) return;
    const measure = () => {
      const next = { w: el.clientWidth, h: el.clientHeight };
      setPane((p) => (p.w === next.w && p.h === next.h ? p : next));
      onPane(next);
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [mode, onPane]);

  // a native listener, because the wheel must not also scroll the page
  useEffect(() => {
    const el = stage.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      const target = (e.target as HTMLElement).closest<HTMLElement>(".es-pane");
      if (!target) return;
      e.preventDefault();
      const r = target.getBoundingClientRect(), c = live.current;
      c.onView(zoomAt(c.view, c.pane, c.image, Math.exp(-e.deltaY / 400), e.clientX - r.left, e.clientY - r.top));
    };
    el.addEventListener("wheel", wheel, { passive: false });
    return () => el.removeEventListener("wheel", wheel);
  }, []);

  // one finger or mouse drags; two fingers pinch
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const down = (e: PointerEvent) => {
    if ((e.target as HTMLElement).closest("button, [role=slider]")) return;
    e.currentTarget.setPointerCapture?.(e.pointerId);
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
  };
  const move = (e: PointerEvent) => {
    const before = pointers.current.get(e.pointerId);
    if (!before) return;
    const now = { x: e.clientX, y: e.clientY };
    const other = [...pointers.current.entries()].find(([id]) => id !== e.pointerId)?.[1];
    pointers.current.set(e.pointerId, now);
    const c = live.current;
    if (other) {
      const was = Math.hypot(before.x - other.x, before.y - other.y), is = Math.hypot(now.x - other.x, now.y - other.y);
      if (was > 0 && is > 0) c.onView(zoomAt(c.view, c.pane, c.image, is / was));
      return;
    }
    c.onView(panBy(c.view, c.pane, c.image, now.x - before.x, now.y - before.y));
  };
  const up = (e: PointerEvent) => { pointers.current.delete(e.pointerId); };

  const keys = (e: KeyboardEvent) => {
    const step = 48;
    const act: Record<string, () => View> = {
      "+": () => zoomAt(view, pane, image, 1.25), "=": () => zoomAt(view, pane, image, 1.25), "-": () => zoomAt(view, pane, image, 0.8), "0": () => FIT,
      ArrowLeft: () => panBy(view, pane, image, step, 0), ArrowRight: () => panBy(view, pane, image, -step, 0),
      ArrowUp: () => panBy(view, pane, image, 0, step), ArrowDown: () => panBy(view, pane, image, 0, -step),
    };
    if (!act[e.key] || (e.target as HTMLElement).getAttribute("role") === "slider") return;
    e.preventDefault();
    onView(act[e.key]());
  };

  const layer = (src: string, alt: string) => (
    <div className="es-layer" style={box.width ? { left: box.left, top: box.top, width: box.width, height: box.height } : { inset: 0 }}>
      <img src={src} alt={alt} draggable={false} />
      {overlays.mask && <img className="es-overlay" data-layer="mask" src={overlays.mask} alt="" draggable={false} />}
      {overlays.protectedAreas && <img className="es-overlay" data-layer="protected" src={overlays.protectedAreas} alt="" draggable={false} />}
      {overlays.faces?.map((f, i) => <span key={i} className="es-face" style={{ left: `${f.x * 100}%`, top: `${f.y * 100}%`, width: `${f.w * 100}%`, height: `${f.h * 100}%` }}>{i + 1}</span>)}
    </div>
  );
  const before = shown ? layer(shown.before, t("esBefore")) : null;
  const after = shown ? layer(shown.after, t("esAfter")) : null;

  return (
    <div ref={stage} className={`es-canvas mode-${mode}`} tabIndex={0} role="group" aria-label={t("esCanvas")}
      onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onKeyDown={keys}>
      {mode === "side" && <>
        <div className="es-pane" data-which="before">{before}<span className="es-tag">{t("esBefore")}</span></div>
        <div className="es-pane" data-which="after">{after}<span className="es-tag">{t("esAfter")}</span></div>
      </>}
      {mode === "original" && <div className="es-pane" data-which="before">{before}<span className="es-tag">{t("esBefore")}</span></div>}
      {mode === "enhanced" && <div className="es-pane" data-which="after">{after}<span className="es-tag">{t("esAfter")}</span></div>}
      {mode === "split" && <div className="es-pane" data-which="split">
        <div className="es-sheet" data-which="before">{before}</div>
        <div className="es-sheet" data-which="after" style={{ clipPath: `inset(0 0 0 ${split}%)` }}>{after}</div>
        <span className="es-tag">{t("esBefore")}</span><span className="es-tag right">{t("esAfter")}</span>
        <SplitHandle value={split} onChange={onSplit} label={t("esSplitHandle")} />
      </div>}
      {children}
    </div>
  );
}

function SplitHandle({ value, onChange, label }: { value: number; onChange: (v: number) => void; label: string }) {
  const dragging = useRef(false);
  const set = (v: number) => onChange(Math.round(Math.min(100, Math.max(0, v))));
  return (
    <div className="es-split" style={{ left: `${value}%` }} role="slider" tabIndex={0} aria-label={label} aria-orientation="horizontal"
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={value}
      onPointerDown={(e) => { e.stopPropagation(); dragging.current = true; e.currentTarget.setPointerCapture?.(e.pointerId); }}
      onPointerMove={(e) => {
        if (!dragging.current) return;
        const r = e.currentTarget.parentElement!.getBoundingClientRect();
        if (r.width > 0) set(((e.clientX - r.left) / r.width) * 100);
      }}
      onPointerUp={() => { dragging.current = false; }} onPointerCancel={() => { dragging.current = false; }}
      onKeyDown={(e) => {
        const next: Record<string, number> = { ArrowLeft: value - 2, ArrowRight: value + 2, Home: 0, End: 100 };
        if (!(e.key in next)) return;
        e.preventDefault(); e.stopPropagation();
        set(next[e.key]);
      }}><span aria-hidden="true">⇆</span></div>
  );
}
