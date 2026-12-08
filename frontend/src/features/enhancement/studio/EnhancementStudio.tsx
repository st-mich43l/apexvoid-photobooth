import { useCallback, useEffect, useRef, useState, type MutableRefObject } from "react";
import { LivePreviewPanel } from "../LivePreviewPanel";
import { useApp, useT } from "../../../app/state";
import { ErrorNote, Modal } from "../../../shared/ui";
import { useEnhancementPresets, usePreviewSource } from "../presets";
import { AnalysisInspector, type Layers } from "./AnalysisInspector";
import { BeautyControls } from "./BeautyControls";
import { ComparisonStage, type Mode } from "./ComparisonStage";
import { ComparisonToolbar } from "./ComparisonToolbar";
import { EnhancementStatus } from "./EnhancementStatus";
import { SaveBar } from "./SaveBar";
import { SourcePicker } from "./SourcePicker";
import { StyleControls, type Drag } from "./StyleControls";
import { useEnhancementDraft } from "./useEnhancementDraft";
import { useGuestChoice, useStudioAnalysis, useStudioRuntime } from "./useStudioData";
import { useStudioPreview } from "./useStudioPreview";
import { actualPixels, FIT, focusOn, zoomAt, type Size, type View } from "./view";
import "./studio.css";

/** Asks before leaving with unsaved changes. Null when nothing would be lost. */
export type LeaveGuard = MutableRefObject<((proceed: () => void) => void) | null>;

/** Operator workspace: try colour styles and skin enhancement on a real photo, compare, and apply to future booth sessions. */
export function EnhancementStudio({ leave }: { leave?: LeaveGuard }) {
  const { boot, libraryVersion } = useApp();
  const { t } = useT();
  const draft = useEnhancementDraft();
  const { presets, state, reload } = useEnhancementPresets();
  const picker = usePreviewSource();
  const source = picker.resolving ? null : picker.source;
  const runtime = useStudioRuntime();
  const guestChoice = useGuestChoice();
  const analysis = useStudioAnalysis(source);

  const [dragging, setDragging] = useState(false);
  const drag: Drag = { start: () => setDragging(true), end: () => setDragging(false) };
  // full resolution is asked for explicitly, and applies to this photo with these settings only
  const identity = `${source}|${JSON.stringify(draft.draft)}`;
  const [fullFor, setFullFor] = useState("");
  const full = fullFor === identity;
  const preview = useStudioPreview(source, draft.draft, { dragging, full });

  const [mode, setMode] = useState<Mode>("split");
  const [split, setSplit] = useState(50);
  const [view, setView] = useState<View>(FIT);
  const pane = useRef<Size>({ w: 0, h: 0 });
  const onPane = useCallback((s: Size) => { pane.current = s; }, []);
  const shown = preview.shown;
  const image: Size = { w: shown?.preview.width ?? 0, h: shown?.preview.height ?? 0 };
  const face = useRef(-1);
  useEffect(() => { setView(FIT); face.current = -1; }, [source]);

  const [wantActual, setWantActual] = useState(false);
  useEffect(() => {
    if (!wantActual || !shown?.preview.fullResolution || preview.stale) return;
    setView((v) => actualPixels(v, pane.current, image, window.devicePixelRatio));
    setWantActual(false);
  }, [wantActual, shown, preview.stale]); // eslint-disable-line react-hooks/exhaustive-deps
  const actual = () => { if (!shown?.preview.fullResolution) setFullFor(identity); setWantActual(true); };

  const [inspect, setInspect] = useState(false);
  const [layers, setLayers] = useState<Layers>({ faces: true, mask: false, protectedAreas: false });
  const [noFace, setNoFace] = useState(false);
  useEffect(() => { setNoFace(false); }, [source]);
  useEffect(() => { if (inspect && !analysis.data && !analysis.loading && !analysis.error) void analysis.load(); }, [inspect, source, analysis.data]); // eslint-disable-line react-hooks/exhaustive-deps

  /** Each press frames the next face. */
  const nextFace = async () => {
    const a = analysis.data ?? await analysis.load();
    if (!a) { setInspect(true); return; }
    setNoFace(a.faces.length === 0);
    if (!a.faces.length) return;
    face.current = (face.current + 1) % a.faces.length;
    setView(focusOn(a.faces[face.current], pane.current, image));
  };

  const overlayUrl = (layer: string) => `${boot.mediaBase}/enhance/overlay?src=${source}&layer=${layer}&t=${boot.mediaToken}&r=${libraryVersion}`;
  const overlays = inspect && analysis.data && source ? {
    faces: layers.faces ? analysis.data.faces : undefined,
    mask: layers.mask ? overlayUrl("mask") : undefined,
    protectedAreas: layers.protectedAreas ? overlayUrl("protected") : undefined,
  } : {};

  const [pending, setPending] = useState<(() => void) | null>(null);
  useEffect(() => {
    if (!leave) return;
    leave.current = draft.dirty ? (proceed) => setPending(() => proceed) : null;
    return () => { leave.current = null; };
  }, [leave, draft.dirty]);
  const proceed = () => { const go = pending; setPending(null); if (leave) leave.current = null; go?.(); };

  return (
    <div className="es">
      <h1 className="es-title">{t("esTitle")}</h1>
      <SourcePicker source={source} onSource={picker.setSource} />
      <ComparisonToolbar mode={mode} onMode={setMode} zoom={view.zoom} disabled={!shown} faceBusy={analysis.loading}
        onZoom={(f) => setView((v) => zoomAt(v, pane.current, image, f))} onFit={() => { setView(FIT); face.current = -1; }} onActual={actual} onFace={() => { void nextFace(); }} />
      <div className="es-stage">
        <ComparisonStage shown={shown} mode={mode} view={view} onView={setView} split={split} onSplit={setSplit} overlays={overlays} onPane={onPane}>
          {!shown && !preview.error && <div className="es-center muted" role="status"><span className="spinner" aria-hidden="true" /> {t("esRendering")}</div>}
          {preview.error && <div className="es-center">
            <ErrorNote error={preview.error} />
            <div className="row tight">
              <button type="button" onClick={preview.retry}>{t("tryAgain")}</button>
              {source !== "sample" && <button type="button" onClick={() => picker.setSource("sample")}>{t("esUseSample")}</button>}
            </div>
          </div>}
        </ComparisonStage>
        {noFace && <p className="es-notice" role="status">{t("esReasonNoFace")}</p>}
      </div>
      <EnhancementStatus preview={shown?.preview ?? null} presets={presets} busy={preview.busy} analysing={preview.analysing} stale={preview.stale} />
      <div className="es-panel">
        <StyleControls draft={draft.draft} onChange={draft.change} presets={presets} state={state} onRetry={() => { void reload(); }} source={source} drag={drag} />
        <BeautyControls value={draft.draft.beauty} onChange={(beauty) => draft.change({ beauty })} runtime={runtime} drag={drag} />
        <AnalysisInspector open={inspect} onOpen={setInspect} analysis={analysis} layers={layers} onLayers={setLayers} runtime={runtime.state} renderMs={shown?.preview.renderMs} />
        <p className="muted small">{t("esAppliesNote")}</p>
        <LivePreviewPanel />
      </div>
      <SaveBar draft={draft} guestChoice={guestChoice} onApply={() => { void draft.apply(); }} />
      {pending && <Modal title={t("esLeaveTitle")} onClose={() => setPending(null)}>
        <div className="modal-body"><p>{t("esLeaveBody")}</p><ErrorNote error={draft.error} /></div>
        <footer>
          <button type="button" onClick={() => setPending(null)} autoFocus>{t("esStay")}</button>
          <button type="button" className="danger" onClick={() => { draft.revert(); proceed(); }}>{t("esDiscard")}</button>
          <button type="button" className="primary" disabled={draft.saving || draft.conflict} onClick={() => { void draft.apply().then((ok) => { if (ok) proceed(); else setPending(null); }); }}>{t("esApplyLeave")}</button>
        </footer>
      </Modal>}
    </div>
  );
}
