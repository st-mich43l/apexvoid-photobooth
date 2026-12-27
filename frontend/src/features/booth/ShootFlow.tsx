import { useEffect, useRef, useState } from "react";
import { frameDisplayName } from "../../shared/frameInfo";
import { api } from "../../shared/api";
import { FrameSelection } from "../frames/FrameSelection";
import { useLiveStatus } from "../enhancement/useLiveStatus";
import { GuestShoot, PhotoSteps } from "./guest/GuestShoot";
import { GuestAnimation } from "./guest/GuestAnimation";
import { useAnimation } from "./useAnimation";
import { candidateArea } from "./captureGeometry";
import { useShootingArea } from "./useShootingArea";
import { PhotoSelectGrid } from "./guest/PhotoSelectGrid";
import { GuestFinalPreview } from "./guest/GuestFinalPreview";
import { GuestVibeSelector } from "./guest/GuestVibeSelector";
import { guestPhotoUrl, lookCardUrl, lookName } from "./guest/looks";
import { PrimaryAction, SecondaryAction } from "./guest/parts";
import { useGuestReview } from "./guest/useGuestReview";
import { usePhotoSelection } from "./photoSelection";
import { LeaveDialog } from "./LeaveDialog";
import { ResultPrint } from "./ResultPrint";
import { sessionGate } from "./sessionGate";
import { SourceChip } from "./SourceChip";
import { AppliedStyle, PlannedStyleChip } from "../enhancement/StyleChips";
import { formatTranslation, photoCount, translate } from "../../shared/i18n";
import { useLocale } from "../../shared/locale";
import { useApp } from "../../app/state";
import { MediaImage } from "../../shared/MediaImage";
import { ErrorNote, LocalizedDiagnostic, LivePreview, SimulatedRibbon, useAction } from "../../shared/ui";
import type { FrameChoice } from "../../shared/types";

export { PhotoSteps };

/** True after `flag` has been continuously set for `ms` (used to add "ask the host" to a long reconnect). */
function useAfter(flag: boolean, ms: number): boolean {
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!flag) { setLate(false); return; }
    const t = window.setTimeout(() => setLate(true), ms);
    return () => window.clearTimeout(t);
  }, [flag, ms]);
  return late;
}

/** The photo workflow, shared by Studio and Booth. The frame is chosen BEFORE this
 *  component is shown, supplies the frame slots, and stays with the session:
 *  PREVIEW → COUNTDOWN → CAPTURING → REVIEW (retake / change design / accept) → SAVING → COMPLETED.
 *
 *  Leaving a session is never done here directly: everything goes through sessionGate, the one
 *  serialised, idempotent reset, and abandoning an unfinished session asks first. */
export function ShootFlow({ variant, frame: initialFrame, lookId, onChangeFrame, onDone }:
  { variant: "studio" | "booth"; frame: FrameChoice; /** the booth guest's look; absent = the operator's settings */ lookId?: string; onChangeFrame?: (current: FrameChoice) => void; onDone?: () => void }) {
  const { shoot, camera, mediaUrl, frameUrl, toast, settings, boot } = useApp();
  const language = useLocale(settings?.language);
  const t = (key: Parameters<typeof translate>[1]) => translate(language, key);
  const [frame, setFrame] = useState(initialFrame);
  const [changing, setChanging] = useState(false);
  const [composed, setComposed] = useState<{ session: string; mediaId: string } | null>(null);
  const [abandon, setAbandon] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const [ready, setReady] = useState(false); // the previous session's reset is over
  const [mediaReady, setMediaReady] = useState<Record<string, boolean>>({});
  const { busy, error, run, clear } = useAction();
  const booth = variant === "booth";

  // The guest's choice among the captured candidates. One model for Booth and Studio, scoped to the session.
  const selection = usePhotoSelection(shoot.sessionId, shoot.taken, frame.photos);
  useEffect(() => setMediaReady({}), [shoot.sessionId]);
  const previewsReady = shoot.taken.length > 0 && shoot.taken.every((shot) => mediaReady[shot.mediaId] === true);
  const imageStatus = (id: string, isReady: boolean) => setMediaReady((current) => current[id] === isReady ? current : { ...current, [id]: isReady });
  // the session whose frame was changed during review; it sees the new composition before saying yes
  const [reframedSession, setReframedSession] = useState("");
  const reframed = booth && !!reframedSession && reframedSession === shoot.sessionId;
  const guest = useGuestReview(booth && (!!lookId || reframed), shoot, boot, reframed);
  // Before a session exists the preview shows the look the guest picked; the backend forgets it when a session ends.
  useEffect(() => {
    if (booth && lookId && shoot.state === "PREVIEW") void api.setLiveLook(lookId).catch(() => {});
  }, [booth, lookId, shoot.state]);
  const live = useLiveStatus(booth && !!settings?.enhancement?.live?.enabled && shoot.state === "PREVIEW");
  const [pickingLook, setPickingLook] = useState("");
  useEffect(() => setPickingLook(""), [shoot.sessionId, shoot.state]);
  const confirming = useRef(false);
  const confirmComposition = () => {
    if (confirming.current || guest.preview.kind !== "ready" || !guest.sessionId) return;
    confirming.current = true;
    const { preview } = guest.preview, sessionId = guest.sessionId;
    void run(async () => {
      try { await api.confirmComposition(sessionId, preview.revision, preview.key); }
      catch (e) { guest.retry(); throw e; } // an out-of-date preview is made again, never saved
    }).finally(() => { confirming.current = false; });
  };
  const changeLook = () => {
    const next = pickingLook;
    setPickingLook("");
    if (next && next !== guest.view?.lookId) void run(() => guest.setLook(next));
  };
  const submitChoice = () => selection.submit(async (slots) => {
    let ok = true;
    await run(async () => { try { await api.accept(slots); } catch (e) { ok = false; throw e; } });
    return ok;
  });

  const mountState = useRef(shoot.state); // the state this screen was opened in (read synchronously, before any await)

  // enter: wait for any reset still running, clear a leftover finished/failed session (through the same gate), then go
  useEffect(() => {
    let alive = true;
    (async () => {
      await sessionGate.ready();
      const st = mountState.current;
      if (st !== "IDLE" && st !== "PREVIEW") await sessionGate.reset();
      if (alive) setReady(true);
    })();
    return () => { alive = false; };
  }, []);

  // bring live view up as soon as a camera is connected
  const started = useRef(false);
  useEffect(() => {
    if (ready && shoot.state === "IDLE" && camera.device && camera.state !== "error" && !camera.reconnecting && !started.current) {
      started.current = true;
      run(() => api.startPreview()).finally(() => { started.current = false; });
    }
  }, [ready, shoot.state, camera.device, camera.state, camera.reconnecting]); // eslint-disable-line react-hooks/exhaustive-deps

  // leave: release live view and close what is left (idempotent; Booth has already done it for Home/Finish, so this is the same reset)
  useEffect(() => () => { void sessionGate.reset(); }, []);

  const s = shoot;
  const [streamAspect, setStreamAspect] = useState(0);
  // everything the shooting area depends on: when any of it changes, the backend is asked again
  const area = useShootingArea(frame.id, frame.variantId, [s.sessionId, s.state === "PREVIEW" ? "before" : "session", s.taken.length,
    camera.device?.id, camera.liveView, camera.reconnecting, camera.mode?.width, camera.mode?.height, streamAspect.toFixed(3),
    settings?.previewMirror, settings?.outputDpi, settings?.printFit, JSON.stringify(settings?.cameraViews ?? null)].join("|"));
  const showPreview = ["PREVIEW", "COUNTDOWN", "CAPTURING"].includes(s.state);
  const resultId = composed && composed.session === s.sessionId ? composed.mediaId : s.resultId;
  const slow = useAfter(camera.reconnecting, 30_000);
  const animation = useAnimation(s.sessionId, booth && s.state === "COMPLETED");

  const chip = (
    <figure className="frame-side" aria-label={formatTranslation(language, "frameAlt", { name: frameDisplayName(frame, language) })}>
      <img src={frameUrl(frame.id, frame.variantId, 200, frame.caption)} alt="" />
      <figcaption><b>{frameDisplayName(frame, language)}</b><small>{photoCount(language, frame.photos)}</small></figcaption>
    </figure>
  );

  // a different design for the photos that exist: no retake unless the guest picks a frame that needs more photos
  const applyDesign = (c: FrameChoice, d: { useFirst: boolean; restart: boolean }) => {
    setChanging(false);
    if (d.restart) {
      run(async () => { await sessionGate.reset(); setFrame(c); });
      return;
    }
    run(async () => {
      if (s.state === "COMPLETED") {
        const m = await api.composeSession(s.sessionId, c.id, c.variantId, c.caption, d.useFirst);
        setComposed({ session: s.sessionId, mediaId: m.id });
      } else {
        await api.setSessionFrame(s.sessionId, c.id, c.variantId, c.caption, d.useFirst);
        guest.close();
        setReframedSession(s.sessionId);
      }
      setFrame(c);
      toast(formatTranslation(language, "designChanged", { name: c.name }));
    });
  };

  const finish = () => {
    if (finishing) return; // a second tap on Finish does nothing
    setFinishing(true);
    if (onDone) onDone(); else void sessionGate.reset().finally(() => setFinishing(false));
  };
  const startOver = async () => { await sessionGate.reset(); setAbandon(false); };

  const dialogs = (
    <>
      {abandon && (
        <LeaveDialog language={language} state={s.state} taken={s.taken.length} busy={false} confirmLabel={t("startOver")} onKeep={() => setAbandon(false)} onLeave={() => { void startOver(); }} />
      )}
      {changing && (
        <div className="design-picker" role="dialog" aria-modal="true" aria-label={t("changeDesign")}>
          <FrameSelection variant={variant} takenPhotos={s.taken.length} pool={s.state === "REVIEW"} initial={{ id: frame.id, variantId: frame.variantId, caption: frame.caption }}
            title={t("designTitle")} backLabel={t("keepDesign")} confirmLabel={t("useDesign")} busy={busy} onConfirm={applyDesign} onBack={() => setChanging(false)} />
        </div>
      )}
    </>
  );

  if (booth) {
    const view = guest.view;
    const look = view?.looks.find((l) => l.id === view.lookId);
    const openLooks = view?.canChange ? () => setPickingLook(view.lookId) : undefined;
    const approval = guest.approving ? (
      <GuestFinalPreview state={guest.preview} language={language} busy={busy} onConfirm={confirmComposition} onBack={guest.close} onRetry={guest.retry}
        onSkip={view?.requirePreviews ? undefined : () => { const slots = guest.slots; void run(() => api.accept(slots)); }} onChangeLook={openLooks} />
    ) : undefined;
    const showLooks = !!view && view.thumbnails && view.processed;
    return (
      <div className="shoot booth g-screen">
        <GuestShoot language={language} s={s} camera={camera} frame={frame} countdownSeconds={settings?.countdownSeconds} plannedShots={Math.max(settings?.shots ?? 8, frame.photos)} busy={busy} error={!!error} onClearError={clear} slow={slow}
          mediaUrl={mediaUrl} frameUrl={frameUrl} resultId={resultId} finishing={finishing}
          print={resultId ? <ResultPrint mediaId={resultId} booth /> : null}
          styleNote={resultId ? <AppliedStyle mediaId={resultId} language={language} forGuest={!!lookId} /> : null}
          animation={<GuestAnimation state={animation} mediaUrl={mediaUrl} language={language} />}
          liveFallback={!!live?.fallback}
          onStart={() => run(() => lookId ? api.startGuestShooting(frame.id, frame.variantId, frame.caption, lookId) : api.startShooting(frame.id, frame.variantId, frame.caption))}
          approval={approval}
          lookUrl={showLooks ? (id) => guestPhotoUrl(boot, view.sessionId, id, view.revision) : undefined} lookFallback={!view?.requirePreviews}
          lookControl={openLooks && look ? <SecondaryAction icon="swap" className="g-small g-look-btn" disabled={busy} onClick={openLooks}>{t("changeVibe")}<small>{lookName(look, language)}</small></SecondaryAction> : undefined}
          onChangeFrame={onChangeFrame ? () => onChangeFrame(frame) : undefined}
          selection={selection} previewsReady={previewsReady} onImageStatus={imageStatus} area={area} streamAspect={streamAspect} onStreamAspect={setStreamAspect} onContinue={() => { if (view || reframed) guest.open(selection.slots); else void submitChoice(); }} onCancel={() => setAbandon(true)}
          onChangeDesign={() => setChanging(true)} onFinish={finish}
          onRetryPreview={() => { clear(); started.current = false; run(() => api.startPreview()); }}
          onRestartPreview={() => { clear(); run(async () => { await api.stopLiveView(); await api.startPreview(); }); }} onReset={() => { void sessionGate.reset(); }} />
        {dialogs}
        {pickingLook && view && s.state === "REVIEW" && (
          <div className="design-picker g-look-picker" role="dialog" aria-modal="true" aria-label={t("changeVibe")}>
            <h2>{t("vibeTitle")}</h2>
            <GuestVibeSelector looks={view.looks} selected={pickingLook} onSelect={setPickingLook} language={language} cardUrl={(id) => lookCardUrl(boot, id, view.sample, view.sessionId)} />
            <div className="g-actions">
              <SecondaryAction onClick={() => setPickingLook("")}>{t("keepVibe")}</SecondaryAction>
              <PrimaryAction icon="check" disabled={busy} onClick={changeLook}>{t("useVibe")}</PrimaryAction>
            </div>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="shoot">
      <SimulatedRibbon />
      <SourceChip />
      {s.state === "PREVIEW" && <PlannedStyleChip language={language} />}
      {camera.reconnecting && (booth
        ? <div className="reconnect-card" role="status"><div className="spinner" /><div><strong>{t("reconnecting")}</strong><span>{t("safePhotos")}{slow ? t("slowReconnect") : ""}</span></div></div>
        : <div className="note warn">{t("studioReconnect")}</div>)}
      {!booth && <ErrorNote error={error} onClose={clear} />}
      {booth && error && <div className="note warn" role="alert"><div>{t("errorGuest")}</div><button onClick={clear}>{t("ok")}</button></div>}

      {!camera.device && !camera.reconnecting && (
        <div className="note warn">{booth ? "The camera is not ready. Please ask the host." : t("studioNoCamera")}</div>
      )}

      {showPreview && (
        <div className="stage-row">
          <div className="stage">
            <LivePreview styled className="stage-preview" />
            {s.state === "COUNTDOWN" && s.remaining > 0 && <div className="count" key={`${s.slot}-${s.remaining}`} aria-live="assertive"><span>{s.remaining}</span></div>}
            {s.state === "CAPTURING" && <div className="flash" aria-live="polite"><span>{t("smile")}</span></div>}
            {s.state !== "PREVIEW" && <PhotoSteps language={language} total={s.shots} taken={s.taken.length} current={s.slot} />}
          </div>
          {chip}
        </div>
      )}

      {s.state === "IDLE" && !error && <div className="center-msg"><div className="spinner" />{t("cameraPreparing")}</div>}
      {s.state === "IDLE" && error && booth && (
        <div className="center-msg"><p>{t("cameraStartError")}</p><button className="primary big" onClick={() => { clear(); started.current = false; run(() => api.startPreview()); }}>{t("tryAgain")}</button></div>
      )}

      {s.state === "PREVIEW" && (
        <div className="controls">
          {onChangeFrame && <button disabled={busy} onClick={() => onChangeFrame(frame)}>{t("changeFrame")}</button>}
          <button className="shutter" disabled={busy || !camera.liveView || camera.reconnecting} onClick={() => run(() => api.startShooting(frame.id, frame.variantId, frame.caption))}>
            {booth ? t("startShooting") : t("start")} · {photoCount(language, Math.max(settings?.shots ?? 8, frame.photos))}
          </button>
          <p className="muted">{formatTranslation(language, "countPrompt", { photos: Math.max(settings?.shots ?? 8, frame.photos), count: frame.photos })}</p>
        </div>
      )}

      {s.state === "COUNTDOWN" && (
        <div className="controls"><button onClick={() => setAbandon(true)} disabled={busy}>{t("cancel")}</button></div>
      )}
      {s.state === "CAPTURING" && <div className="controls"><p className="muted">{t("holdStill")}</p></div>}

      {s.state === "REVIEW" && (
        <div className="review">
          {s.warning && <div className="note warn"><LocalizedDiagnostic text={s.warning} summary="captureWarning" /></div>}
          <h2>{t("selectHeading")}</h2>
          <p className="muted">{t("selectHint")}</p>
          <div className="pick-count" role="status" aria-live="polite"><b>{formatTranslation(language, "selectedCount", { selected: selection.count, required: selection.required })}</b>
            {" "}<span className="muted">{selection.complete ? formatTranslation(language, "selectionReady", { count: selection.required }) : selection.remaining === 1 ? t("chooseMoreOne") : formatTranslation(language, "chooseMoreMany", { count: selection.remaining })}</span></div>
          <PhotoSelectGrid candidates={s.taken} selection={selection} mediaUrl={mediaUrl} language={language} disabled={busy || selection.submitting} onImageStatus={imageStatus}
            crop={(order) => candidateArea(area, order)} cropShape={area ? area.area.sourceW / area.area.sourceH : 0}
            renderExtra={(shot) => (
              // operator-only: the guest screen has no retake
              <button className="g-pick-retake" disabled={busy || camera.reconnecting} onClick={() => run(() => api.retake(shot.slot))}>{translate(language, "retake")} {formatTranslation(language, "photoNumber", { number: shot.slot + 1 })}</button>
            )} />
          <div className="review-frame">{chip}<button disabled={busy} onClick={() => setChanging(true)}>{t("changeDesign")}</button></div>
          <div className="controls">
            <button disabled={busy} onClick={() => setAbandon(true)}>{t("startOver")}</button>
            <button className="primary big" disabled={busy || selection.submitting || !selection.complete || !previewsReady} onClick={() => { void submitChoice(); }}>{t("continueLabel")}</button>
          </div>
        </div>
      )}

      {s.state === "SAVING" && <div className="center-msg"><div className="spinner" />{t("saving")}</div>}

      {s.state === "COMPLETED" && (
        <div className="done">
          <h2>{booth ? t("allDone") : t("saved")}</h2>
          {booth && <p className="muted">{t("photosReady")}</p>}
          {resultId && <AppliedStyle mediaId={resultId} language={language} />}
          {s.warning && <div className="note warn"><LocalizedDiagnostic text={s.warning} summary="captureWarning" /></div>}
          <div className="result">
            {resultId
              ? <MediaImage className="strip" diagnosticId={resultId} src={mediaUrl(resultId, "preview")} alt={t("photoStripAlt")} revision={resultId} />
              : <div className={`thumbs n${s.shots}`}>{s.taken.map((t) => <MediaImage key={t.mediaId} diagnosticId={t.mediaId} src={mediaUrl(t.mediaId, "preview")} alt="" revision={t.mediaId} />)}</div>}
          </div>
          <div className="controls">
            <button disabled={busy || finishing} onClick={() => setChanging(true)}>{t("changeDesign")}</button>
            {resultId && <ResultPrint mediaId={resultId} booth={booth} />}
            <button className="primary big" disabled={finishing} onClick={finish}>{booth ? t("finish") : t("newSession")}</button>
          </div>
        </div>
      )}

      {s.state === "ERROR" && (
        <div className="center-msg">
          <div className="note err">
            <div><strong>{booth ? "We couldn’t take that photo." : s.error}</strong>
              <div className="action">{booth ? "Your other photos are safe. Tap below to try again, or ask the host." : s.errorAction}</div></div>
          </div>
          <button className="primary big" onClick={() => { void sessionGate.reset(); }}>{t("tryAgain")}</button>
        </div>
      )}

      {s.state === "CANCELLED" && (
        <div className="center-msg"><p>{t("sessionCancelled")}</p><button className="primary big" onClick={() => { void sessionGate.reset(); }}>{t("startAgain")}</button></div>
      )}

      {dialogs}
    </div>
  );
}
