import { useEffect, useRef, useState, type ImgHTMLAttributes, type ReactNode, type RefObject } from "react";
import { useLocale } from "./locale";
import { formatTranslation, translate, type TranslationKey } from "./i18n";
import { useApp } from "../app/state";
import { AppError, toAppError } from "./api";
import type { Support } from "./types";

export type BadgeKind = "ok" | "warn" | "err" | "info" | "sim";
export function Badge({ kind, children }: { kind: BadgeKind; children: ReactNode }) {
  return <span className={`badge ${kind}`}>{children}</span>;
}

export function SupportBadge({ v }: { v: Support }) {
  const language = useLocale();
  if (v === "supported") return <Badge kind="ok">{translate(language, "uiSupported")}</Badge>;
  if (v === "unsupported") return <Badge kind="err">{translate(language, "uiUnsupported")}</Badge>;
  return <Badge kind="warn">{translate(language, "uiUnverified")}</Badge>;
}

/** Message + action, as produced by app.UserError. */
export function ErrorNote({ error, onClose }: { error: AppError | string | null | undefined; onClose?: () => void }) {
  const language = useLocale();
  if (!error) return null;
  const e = typeof error === "string" ? new AppError(error) : error;
  const errorKeys = { pin_wrong: "pinWrong", pin_locked: "pinLocked", pin_unavailable: "pinUnavailable", pin_setting_failed: "pinSettingFailed", camera_error: "errorCamera", capture_error: "errorCapture", frame_error: "errorFrame", printer_error: "errorPrinter", storage_error: "errorStorage", recording_error: "errorRecording", export_error: "errorExport" } as const;
  const key = e.code && e.code in errorKeys ? errorKeys[e.code as keyof typeof errorKeys] : undefined;
  const localized = key ? formatTranslation(language, key, e.params ?? {}) : "";
  return (
    <div className="note err" role="alert">
      <div>{key && (language === "vi" || e.code?.startsWith("pin_")) ? <><strong>{localized}</strong><details><summary>{translate(language, "technicalDetails")}</summary>{e.message}{e.action && <div className="action">{e.action}</div>}</details></> : <><strong>{e.message}</strong>{e.action && <div className="action">{e.action}</div>}</>}</div>
      {onClose && <button className="ghost" onClick={onClose} aria-label={translate(language, "dismiss")}>✕</button>}
    </div>
  );
}

/** Show a localized summary while keeping the original diagnostic available. */
export function LocalizedDiagnostic({ text, summary }: { text: string; summary: TranslationKey }) {
  const language = useLocale();
  return language === "vi" ? <>{translate(language, summary)}<details><summary>{translate(language, "technicalDetails")}</summary>{text}</details></> : <>{text}</>;
}

/** Runs an async action, tracking busy + error. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<AppError | null>(null);
  const run = async <T,>(f: () => Promise<T>): Promise<T | undefined> => {
    setBusy(true); setError(null);
    try { return await f(); } catch (e) { setError(toAppError(e)); return undefined; } finally { setBusy(false); }
  };
  return { busy, error, run, clear: () => setError(null) };
}

/** The simulated camera must never look like a real one. */
export function SimulatedRibbon() {
  const { camera } = useApp();
  const language = useLocale();
  if (!camera.device?.simulated) return null;
  return <div className="ribbon" role="alert">{translate(language, "simulatedRibbon")}</div>;
}

/**
 * An <img> showing a camera stream (MJPEG), the only way one may be shown. The web view keeps reading such a stream after
 * the element is removed, and it allows only six connections to one server: left-over streams end up blocking every
 * photograph. So the address is taken off the element when it goes away or changes.
 */
export function StreamImage({ src, imgRef, ...rest }: Omit<ImgHTMLAttributes<HTMLImageElement>, "src"> & { src: string; imgRef?: RefObject<HTMLImageElement | null> }) {
  const own = useRef<HTMLImageElement>(null);
  const ref = imgRef ?? own;
  useEffect(() => {
    const el = ref.current;
    el?.setAttribute("src", src);
    return () => { el?.removeAttribute("src"); };
  }, [ref, src]);
  return <img ref={ref} {...rest} />;
}

/** Live view: an <img> on the loopback MJPEG stream, re-opened after drops.
 *  `mediaStyle` replaces the default fit so a caller can show only part of the picture (the capture guide);
 *  `onAspect` reports the picture's real width/height once the stream has delivered a frame. */
export function LivePreview({ className = "", fit = "contain", objectPosition = "50% 50%", mediaStyle, onAspect, styled = false }:
  { className?: string; fit?: "contain" | "cover"; objectPosition?: string; mediaStyle?: React.CSSProperties; onAspect?: (aspect: number) => void; /** show the session's colour style when the operator has switched the live style on */ styled?: boolean }) {
  const { camera, previewUrl: rawUrl, liveUrl, settings } = useApp();
  const language = useLocale(settings?.language);
  const [failed, setFailed] = useState(0);
  const timer = useRef<number | undefined>(undefined);
  const img = useRef<HTMLImageElement>(null);
  // a styled stream that will not open must not leave the guest without a picture
  const wantsStyle = styled && !!settings?.enhancement?.live?.enabled;
  const previewUrl = wantsStyle && failed < 2 ? liveUrl : rawUrl;
  const report = useRef(onAspect);
  report.current = onAspect;
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const on = camera.liveView && camera.state !== "disconnected" && camera.state !== "error";
  // a camera that went away and came back gets the styled stream another try
  useEffect(() => setFailed(0), [rawUrl, liveUrl, wantsStyle, on]);
  // an MJPEG <img> may never fire "load": look for its first frame's size until it has one
  useEffect(() => {
    if (!on || !report.current) return;
    let tries = 0;
    const look = () => {
      const el = img.current;
      if (el && el.naturalWidth > 0 && el.naturalHeight > 0) { report.current?.(el.naturalWidth / el.naturalHeight); return true; }
      return ++tries > 80;
    };
    if (look()) return;
    const id = window.setInterval(() => { if (look()) window.clearInterval(id); }, 250);
    return () => window.clearInterval(id);
  }, [on, previewUrl, failed]);
  if (!on) {
    return (
      <div className={`preview empty ${className}`}>
        <div>
          {translate(language, camera.reconnecting ? "previewReconnecting" : camera.device ? "previewOff" : "previewNoCamera")}
        </div>
      </div>
    );
  }
  return (
    <div className={`preview ${settings?.previewMirror ? "mirrored" : ""} ${className}`}>
      <StreamImage
        imgRef={img}
        key={`${previewUrl}-${failed}`}
        src={previewUrl}
        alt={translate(language, "previewAlt")}
        style={mediaStyle ?? { objectFit: fit, objectPosition }}
        onLoad={(e) => { const el = e.currentTarget; if (el.naturalWidth > 0) report.current?.(el.naturalWidth / el.naturalHeight); }}
        onError={() => { timer.current = window.setTimeout(() => setFailed((n) => n + 1), 800); }}
      />
    </div>
  );
}

const FOCUSABLE = 'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** A dialog that behaves like one: focus moves inside, Tab stays inside, Escape closes, and focus returns to where it was. */
export function Modal({ title, onClose, children, wide }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean }) {
  const language = useLocale();
  const box = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    const node = box.current;
    // an element inside that asked for focus (autoFocus, the safe default button) keeps it; otherwise the first control
    if (node && !node.contains(document.activeElement)) (node.querySelector<HTMLElement>("footer button, " + FOCUSABLE) ?? node).focus();
    const f = (e: KeyboardEvent) => {
      if (e.key === "Escape") { e.stopPropagation(); closeRef.current(); return; }
      if (e.key !== "Tab" || !node) return;
      const items = Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE));
      if (items.length === 0) { e.preventDefault(); return; }
      const first = items[0], last = items[items.length - 1], cur = document.activeElement;
      if (e.shiftKey && (cur === first || !node.contains(cur))) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && (cur === last || !node.contains(cur))) { e.preventDefault(); first.focus(); }
    };
    window.addEventListener("keydown", f);
    return () => { window.removeEventListener("keydown", f); if (before && document.contains(before)) before.focus(); };
  }, []);
  return (
    <div className="modal-back" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={box} className={`modal ${wide ? "wide" : ""}`} role="dialog" aria-modal="true" aria-label={title} tabIndex={-1}>
        <header><h2>{title}</h2><button className="ghost" onClick={onClose} aria-label={translate(language, "close")}>✕</button></header>
        {children}
      </div>
    </div>
  );
}

export function Confirm({ title, body, confirmLabel, danger, onYes, onNo }:
  { title: string; body: ReactNode; confirmLabel: string; danger?: boolean; onYes: () => void; onNo: () => void }) {
  const language = useLocale();
  return (
    <Modal title={title} onClose={onNo}>
      <div className="modal-body">{body}</div>
      <footer>
        <button onClick={onNo}>{translate(language, "cancel")}</button>
        <button className={danger ? "danger" : "primary"} onClick={onYes} autoFocus>{confirmLabel}</button>
      </footer>
    </Modal>
  );
}
