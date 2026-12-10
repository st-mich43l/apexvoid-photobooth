import { useCallback, useEffect, useRef, useState } from "react";
import { useApp, useT } from "../../app/state";
import { api, toAppError, type AppError } from "../../shared/api";
import type { CameraView, Frame, NormRect, ShootingArea } from "../../shared/types";
import { frameDisplayName } from "../../shared/frameInfo";
import { Badge, ErrorNote, useAction } from "../../shared/ui";
import { PageHeader, StateBlock } from "../studio/operator/parts";
import { ShotStage } from "../booth/guest/ShotStage";

const percent = (v: number) => `${(v * 100).toFixed(1)}%`;
const rectText = (r: NormRect) => `${percent(r.x)}, ${percent(r.y)}, ${percent(r.w)}, ${percent(r.h)}`;
const size = (w: number, h: number) => (w > 0 && h > 0 ? `${w} × ${h} px` : "—");

/**
 * What each photo window of a frame keeps of the camera's picture, and how that is shown on the live view. Every number
 * comes from the backend (internal/app/shooting_api.go); nothing here changes a photograph or a print.
 */
export function ShootingAreaPage() {
  const { camera, settings, libraryVersion } = useApp();
  const { t, tf } = useT();
  const [frames, setFrames] = useState<Frame[]>();
  const [frameId, setFrameId] = useState("");
  const [area, setArea] = useState<ShootingArea>();
  const [grid, setGrid] = useState("");
  const [target, setTarget] = useState("");
  const [streamAspect, setStreamAspect] = useState(0);
  const [error, setError] = useState<AppError | null>(null);
  const [reload, setReload] = useState(0);
  const live = useAction();
  const request = useRef(0);

  useEffect(() => {
    let current = true;
    api.listFrames(true).then((r) => {
      if (!current) return;
      setFrames(r.frames);
      setFrameId((id) => (r.frames.some((f) => f.id === id) ? id : r.frames.find((f) => f.id === settings.templateId)?.id ?? r.frames[0]?.id ?? ""));
    }).catch((e) => { if (current) setError(toAppError(e)); });
    return () => { current = false; };
  }, [libraryVersion]); // eslint-disable-line react-hooks/exhaustive-deps

  // the figures follow the camera, its stream shape and the display settings; the composed grid only the frame
  const cameraKey = [camera.device?.id, camera.liveView, camera.mode?.width, camera.mode?.height, streamAspect.toFixed(3),
    settings.previewMirror, settings.outputDpi, settings.printFit, JSON.stringify(settings.cameraViews ?? null)].join("|");
  useEffect(() => {
    if (!frameId) return;
    const id = ++request.current;
    api.inspectShootingArea(frameId)
      .then((a) => { if (request.current === id) { setArea(a); setError(null); } })
      .catch((e) => { if (request.current === id) { setArea(undefined); setError(toAppError(e)); } });
  }, [frameId, cameraKey, reload, libraryVersion]);
  useEffect(() => {
    if (!frameId) return;
    let current = true;
    setGrid("");
    api.shootingGridPreview(frameId).then((url) => { if (current) setGrid(url); }).catch(() => { /* the figures above still apply */ });
    return () => { current = false; };
  }, [frameId, reload, libraryVersion, settings.outputDpi]);

  const shown = area?.frameId === frameId ? area : undefined;
  const cam = shown?.camera;
  const frame = frames?.find((f) => f.id === frameId);
  const onAspect = useCallback((a: number) => setStreamAspect(a), []);
  const stillNote = cam?.stillSource === "captured" ? t("shootingStillCaptured") : cam?.stillSource === "stream" ? t("shootingStillStream") : t("shootingStillAssumed");
  const showTarget = () => live.run(async () => setTarget(await api.calibrationGrid()));

  return (
    <div className="page shooting-page">
      <PageHeader title={t("shooting")} sub={t("shootingIntro")}>
        <label>{t("shootingFrame")}{" "}
          <select value={frameId} onChange={(e) => setFrameId(e.target.value)} disabled={!frames}>
            {frames?.map((f) => <option key={f.id} value={f.id}>{frameDisplayName(f, settings.language)}</option>)}
          </select>
        </label>
        <button onClick={() => setReload((n) => n + 1)}>{t("shootingRefresh")}</button>
      </PageHeader>
      <ErrorNote error={error ?? live.error} />
      {!shown && !error && <StateBlock kind="loading">{t("loadingFrames")}</StateBlock>}
      {shown && cam && (<>
        {shown.warnings.map((w) => <div key={w} className="note warn" role="alert">{t(`warn_${w}`)}</div>)}

        <section className="card" aria-label={t("shootingSlots")}>
          <h3>{t("shootingSlots")} <span className="muted small">{frame && frameDisplayName(frame, settings.language)} · {tf("shootingRevision", { revision: shown.revision })} · {shown.dpi} dpi</span></h3>
          <div className="table-scroll">
            <table className="table shooting-table">
              <thead><tr><th>{t("shootingWindow")}</th><th>{t("shootingPhotoNo")}</th><th>{t("shootingSize")}</th><th>{t("shootingPixels")}</th><th>{t("shootingRatio")}</th><th>{t("shootingCrop")}</th></tr></thead>
              <tbody>
                {shown.area.slots.map((s) => (
                  <tr key={s.index}>
                    <td>{s.index + 1}</td><td>{s.photo + 1}</td><td>{s.widthIn.toFixed(3)} × {s.heightIn.toFixed(3)} in</td>
                    <td>{s.window.w} × {s.window.h}</td><td>{s.aspect.toFixed(4)}</td><td>{rectText(s.area)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p><strong>{t("shootingSafe")}:</strong>{" "}
            {shown.area.mode === "none" ? t("shootingSafeNone") : <>
              {rectText(shown.area.safe)} — {shown.area.mode === "single" ? t("shootingSafeSingle") : <>{t("shootingSafeCommon")} ({tf("shootingSafeShare", { share: percent(shown.area.share) })})</>}
            </>}
          </p>
        </section>

        <section className="card" aria-label={t("shootingCameraTitle")}>
          <h3>{t("shootingCameraTitle")} <span className="muted small">{cam.present ? cam.name : ""}</span></h3>
          {!cam.present && <p className="muted">{t("shootingNoCamera")}</p>}
          <table className="table">
            <tbody>
              <tr><td>{t("shootingLive")}</td><td>{size(cam.liveWidth, cam.liveHeight)}</td></tr>
              <tr><td>{t("shootingStill")}</td><td>{size(cam.stillWidth, cam.stillHeight)} <span className="muted small">{stillNote}</span></td></tr>
              <tr><td>{t("shootingRotation")}</td><td>{cam.rotate}°</td></tr>
              <tr><td>{t("shootingMirror")}</td><td>{cam.mirrored ? t("shootingOn") : t("shootingOff")}</td></tr>
              <tr><td>{t("shootingMapping")}</td><td><Badge kind={cam.mapping === "unverified" ? "warn" : cam.mapping === "simulated" ? "sim" : "ok"}>{t(`mapping_${cam.mapping}`)}</Badge></td></tr>
            </tbody>
          </table>
        </section>

        <div className="shooting-previews">
          <section className="card" aria-label={t("shootingGridTitle")}>
            <h3>{t("shootingGridTitle")}</h3>
            <p className="muted small">{t("shootingGridHint")}</p>
            {grid ? <img className="shooting-grid" src={grid} alt={t("shootingGridAlt")} /> : <div className="spinner" />}
          </section>
          {cam.present && (
            <section className="card" aria-label={t("shootingLiveTitle")}>
              <h3>{t("shootingLiveTitle")}</h3>
              <div className="shoot-stage"><ShotStage area={shown} streamAspect={streamAspect} onAspect={onAspect} language={settings.language} /></div>
              {!camera.liveView && <button className="primary" disabled={live.busy} onClick={() => live.run(() => api.startLiveView())}>{t("startPreview")}</button>}
            </section>
          )}
        </div>

        {cam.present && cam.adjustable && <CameraViewForm key={`${cam.id}|${cam.rotate}|${cam.mapping}|${JSON.stringify(cam.fov)}`} area={shown} />}
        {cam.present && (
          <section className="card" aria-label={t("shootingTarget")}>
            {target
              ? <><img className="shooting-target" src={target} alt={t("shootingTarget")} /><p><a href={target} download="apexvoid-calibration-grid.png">{t("shootingTarget")}</a></p></>
              : <button onClick={showTarget} disabled={live.busy}>{t("shootingTarget")}</button>}
          </section>
        )}
      </>)}
    </div>
  );
}

/** How the live picture of this camera is displayed on this computer. Captured files are never turned or cropped by it. */
function CameraViewForm({ area }: { area: ShootingArea }) {
  const { toast, setSettings, settings } = useApp();
  const { t } = useT();
  const cam = area.camera;
  const [rotate, setRotate] = useState(cam.rotate);
  const [calibrated, setCalibrated] = useState(cam.mapping === "operator_calibrated");
  const [fov, setFov] = useState(() => ({ x: +(cam.fov.x * 100).toFixed(2), y: +(cam.fov.y * 100).toFixed(2), w: +(cam.fov.w * 100).toFixed(2), h: +(cam.fov.h * 100).toFixed(2) }));
  const act = useAction();
  const store = (view: CameraView) => act.run(async () => {
    await api.setCameraView(cam.id, view);
    const views = { ...(settings.cameraViews ?? {}) };
    if (view.rotate || view.calibrated) views[cam.id] = view; else delete views[cam.id];
    setSettings({ ...settings, cameraViews: views });
    toast(t("shootingSaved"));
  });
  const field = (key: keyof typeof fov, label: string) => (
    <label>{label} <input type="number" step="0.1" value={Number.isNaN(fov[key]) ? "" : fov[key]} disabled={!calibrated} onChange={(e) => setFov((v) => ({ ...v, [key]: e.target.valueAsNumber }))} /> %</label>
  );
  const valid = !calibrated || (Math.abs(fov.x) <= 100 && Math.abs(fov.y) <= 100 && fov.w >= 10 && fov.w <= 300 && fov.h >= 10 && fov.h <= 300);
  return (
    <section className="card" aria-label={t("shootingCalibrate")}>
      <h3>{t("shootingCalibrate")}</h3>
      <p className="muted small">{t("shootingCalibrateHint")}</p>
      <ErrorNote error={act.error} />
      <div className="row tight">
        <label>{t("shootingRotate")}{" "}
          <select value={rotate} onChange={(e) => setRotate(Number(e.target.value))}>{[0, 90, 180, 270].map((d) => <option key={d} value={d}>{d}°</option>)}</select>
        </label>
        <label className="inline"><input type="checkbox" checked={calibrated} onChange={(e) => setCalibrated(e.target.checked)} /> {t("shootingMeasured")}</label>
      </div>
      <div className="row tight">{field("x", t("shootingFovX"))}{field("y", t("shootingFovY"))}{field("w", t("shootingFovW"))}{field("h", t("shootingFovH"))}</div>
      <div className="row tight">
        <button className="primary" disabled={act.busy || !valid} onClick={() => store({ rotate, calibrated, fovX: calibrated ? fov.x / 100 : 0, fovY: calibrated ? fov.y / 100 : 0, fovW: calibrated ? fov.w / 100 : 0, fovH: calibrated ? fov.h / 100 : 0 })}>{t("shootingSave")}</button>
        <button disabled={act.busy} onClick={() => store({ rotate: 0, calibrated: false, fovX: 0, fovY: 0, fovW: 0, fovH: 0 })}>{t("shootingReset")}</button>
      </div>
    </section>
  );
}
