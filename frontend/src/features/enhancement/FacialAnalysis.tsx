import { useEffect, useRef, useState } from "react";
import { useApp, useT } from "../../app/state";
import { api } from "../../shared/api";
import type { FaceStatus } from "../../shared/types";

const LAYERS = [
  ["boxes", "facesLayerBoxes", true], ["marks", "facesLayerMarks", true], ["tracks", "facesLayerTracks", true],
  ["skin", "facesLayerSkin", true], ["protected", "facesLayerProtected", false],
] as const;

type Key = Parameters<ReturnType<typeof useT>["t"]>[0];
const STATES: Record<string, Key> = {
  off: "facesStateOff", starting: "facesStateStarting", running: "facesStateRunning", paused: "facesStatePaused",
  overloaded: "facesStateOverloaded", unavailable: "facesStateUnavailable", failing: "facesStateFailing", unsupported: "facesStateUnsupported",
};
const TRACKS: Record<string, Key> = { tentative: "facesTrackTentative", tracked: "facesTrackTracked", lost: "facesTrackLost" };
const HOLDS: Record<string, Key> = {
  waiting: "facesHoldWaiting", tentative: "facesHoldTentative", lost: "facesHoldLost", overlap: "facesHoldOverlap", expired: "facesHoldExpired",
  moved: "facesHoldMoved", changed: "facesHoldChanged", edge: "facesHoldEdge", not_skin: "facesHoldNotSkin",
};

const whole = (v: number) => Math.round(v);
const one = (v: number) => (Math.round(v * 10) / 10).toFixed(1);

/** Experimental facial analysis for the operator. Closed by default; nothing is analysed until it is opened and switched on.
 *  The switch is not a setting: it is forgotten with the screen. */
export function FacialAnalysis() {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const [on, setOn] = useState(false);
  return (
    <div className="faces-panel">
      <button type="button" aria-expanded={open} onClick={() => { setOpen((v) => !v); setOn(false); }}>{t("facesTitle")}</button>
      {open && <>
        <p className="muted small">{t("facesHint")}</p>
        <label className="check"><input type="checkbox" checked={on} onChange={(ev) => setOn(ev.target.checked)} /> {t("facesEnable")}</label>
        {on && <Diagnostics />}
      </>}
    </div>
  );
}

function Diagnostics() {
  const { camera, facesUrl } = useApp();
  const { t } = useT();
  const [layers, setLayers] = useState<Record<string, boolean>>(() => Object.fromEntries(LAYERS.map(([k, , on]) => [k, on])));
  const [starting, setStarting] = useState(false);
  const [startFailed, setStartFailed] = useState(false);
  const status = useFaceStatus();
  const showing = camera.liveView && camera.state !== "disconnected" && camera.state !== "error";
  const url = facesUrl + LAYERS.filter(([k]) => layers[k]).map(([k]) => `&${k}=1`).join("");
  const start = () => {
    setStarting(true); setStartFailed(false);
    api.startLiveView().catch(() => setStartFailed(true)).finally(() => setStarting(false));
  };
  return (
    <>
      <fieldset className="faces-layers">
        <legend>{t("facesShow")}</legend>
        {LAYERS.map(([k, label]) => <label key={k} className="check"><input type="checkbox" checked={layers[k]} onChange={(ev) => setLayers((l) => ({ ...l, [k]: ev.target.checked }))} /> {t(label)}</label>)}
      </fieldset>
      {!camera.liveView && camera.device && <p><button type="button" disabled={starting} onClick={start}>{t("liveStartCamera")}</button>{startFailed && <span className="warn-text small" role="alert"> {t("errorCamera")}</span>}</p>}
      {showing && <figure className="faces-view"><Stream url={url} alt={t("facesAlt")} /><figcaption>{t("facesCaption")}</figcaption></figure>}
      {status && <Numbers status={status} />}
    </>
  );
}

/** The analysis view. Closing the connection is what stops the analysis, so the source is cleared, not only removed. */
function Stream({ url, alt }: { url: string; alt: string }) {
  const [attempt, setAttempt] = useState(0);
  const img = useRef<HTMLImageElement>(null);
  const timer = useRef<number | undefined>(undefined);
  const src = `${url}&a=${attempt}`;
  useEffect(() => {
    const el = img.current;
    el?.setAttribute("src", src);
    return () => { window.clearTimeout(timer.current); el?.removeAttribute("src"); };
  }, [src]);
  return <img ref={img} alt={alt} onError={() => { timer.current = window.setTimeout(() => setAttempt((n) => n + 1), 800); }} />;
}

function useFaceStatus(every = 500): FaceStatus | null {
  const [status, setStatus] = useState<FaceStatus | null>(null);
  useEffect(() => {
    let alive = true;
    const ask = () => api.facialStatus().then((s) => { if (alive) setStatus(s ?? null); }).catch(() => { if (alive) setStatus(null); });
    void ask();
    const id = window.setInterval(ask, every);
    return () => { alive = false; window.clearInterval(id); };
  }, [every]);
  return status;
}

function Numbers({ status: s }: { status: FaceStatus }) {
  const { t } = useT();
  return (
    <div className="live-diagnostics">
      <p className={`small ${["unavailable", "failing", "overloaded", "unsupported"].includes(s.state) ? "warn-text" : "muted"}`} role="status">{t(STATES[s.state] ?? "facesStateOff")}</p>
      <dl>
        <dt>{t("facesDetected")}</dt><dd>{s.detected}</dd>
        <dt>{t("facesTracked")}</dt><dd>{s.tracked}</dd>
        <dt>{t("facesMasked")}</dt><dd>{s.masked}</dd>
        <dt>{t("facesRate")}</dt><dd>{one(s.detectHz)} / {one(s.segmentHz)} Hz</dd>
        <dt>{t("facesDetectTime")}</dt><dd>p50 {whole(s.detectP50)} ms · p95 {whole(s.detectP95)} ms</dd>
        <dt>{t("facesSkinTime")}</dt><dd>p50 {whole(s.segmentP50)} ms · p95 {whole(s.segmentP95)} ms</dd>
        <dt>{t("facesFollowTime")}</dt><dd>p50 {one(s.followP50)} ms · p95 {one(s.followP95)} ms</dd>
        <dt>{t("facesLosses")}</dt><dd>{s.lost} / {s.recovered} / {s.cuts}</dd>
        <dt>{t("facesDiscarded")}</dt><dd>{s.stale} / {s.errors}</dd>
      </dl>
      {s.tracks.length > 0 && <table className="faces-tracks">
        <thead><tr><th>{t("facesColTrack")}</th><th>{t("facesColState")}</th><th>{t("facesColConfidence")}</th><th>{t("facesColMask")}</th></tr></thead>
        <tbody>
          {s.tracks.map((track) => <tr key={track.track}>
            <td>{track.track}</td>
            <td>{t(TRACKS[track.state] ?? "facesTrackLost")}</td>
            <td>{whole(track.confidence * 100)}%</td>
            <td>{track.maskAgeMs >= 0 ? `${track.maskAgeMs} ms` : t(HOLDS[track.hold ?? ""] ?? "facesHoldWaiting")}</td>
          </tr>)}
        </tbody>
      </table>}
    </div>
  );
}
