import { useEffect, useRef, useState } from "react";
import { api, toAppError } from "../../shared/api";
import { leaveFullscreen } from "../../shared/fullscreen";
import { exitImpact, safeExit, ExitWindowError, type ExitProgress } from "./safeExit";
import { sessionGate } from "./sessionGate";
import { useLocale } from "../../shared/locale";
import { formatTranslation, translate } from "../../shared/i18n";
import { useApp } from "../../app/state";
import { Modal } from "../../shared/ui";

/** "Exit Booth Mode and return to Studio?" — opened by the Exit button, Esc, or the corner long-press. */
export function ExitDialog({ onClose, onExited, leave = leaveFullscreen }: { onClose: () => void; onExited: () => void; leave?: () => Promise<void> }) {
  const { video, shoot, settings } = useApp();
  const language = useLocale(settings.language);
  const t = (key: Parameters<typeof translate>[1]) => translate(language, key);
  const [pin, setPin] = useState("");
  const [busy, setBusy] = useState(false);
  const [step, setStep] = useState<ExitProgress | "">("");
  const [error, setError] = useState("");
  const [windowStuck, setWindowStuck] = useState(false);

  // safeExit polls the *latest* state, not the value captured when it started
  const v = useRef(video); v.current = video;
  const s = useRef(shoot); s.current = shoot;

  const impact = exitImpact(video, shoot);
  const needPin = settings.kioskPinSet;
  const stay = useRef<HTMLButtonElement>(null);
  useEffect(() => { if (!needPin) stay.current?.focus(); }, [needPin]);

  // operator access comes back only here, after everything is saved, and the backend checks the PIN again
  const restore = async () => { await api.leaveBooth(pin); onExited(); };

  const go = async () => {
    setError(""); setBusy(true);
    try {
      if (needPin) {
        try { await api.verifyKioskPin(pin); } catch (e) { setPin(""); throw e; }
      }
      await safeExit({
        getVideo: () => v.current, getShoot: () => s.current,
        stopRecording: () => api.stopRecording(),
        // the same coordinated reset every other way out uses, so Exit during a Finish cannot overlap it
        cancelShooting: async () => { if (!(await sessionGate.reset())) throw new Error("The photo session could not be closed. Try again in a moment."); },
        leaveFullscreen: leave, onProgress: setStep,
      });
      await restore();
    } catch (e) {
      const err = toAppError(e);
      if (err.code === "pin_wrong") setError(t("pinWrong"));
      else if (err.code === "pin_locked") setError(formatTranslation(language, "pinLocked", { seconds: err.params?.seconds ?? 30 }));
      else if (err.code === "pin_unavailable") setError(t("pinUnavailable"));
      else setError(language === "vi" ? t("exitSafeError") : err.action ? `${err.message} ${err.action}` : err.message);
      // the data was saved/cancelled safely; only the window change failed
      if (e instanceof ExitWindowError) setWindowStuck(true);
    } finally { setBusy(false); setStep(""); }
  };

  const stepKeys = { savingVideo: "exitProgressVideoSaving", stoppingVideo: "exitProgressVideoStop", finishingPhoto: "exitProgressPhoto", savingPhotos: "exitProgressPhotosSaving", closingSession: "exitProgressSession", restoringWindow: "exitProgressWindow" } as const;
  const label = impact.recording ? t("stopRecordExit") : t("exitBooth");
  return (
    <Modal title={t("exitTitle")} onClose={busy ? () => {} : onClose}>
      <div className="modal-body exit-dialog">
        {impact.recording && <div className="note warn"><div>{t("exitRecording")}</div></div>}
        {impact.session && !impact.recording && <div className="note warn"><div>{t("exitSession")}</div></div>}
        {impact.saving && <div className="note warn"><div>{t("exitSaving")}</div></div>}
        {needPin && (
          <label className="form-line">{t("operatorPin")}
            <input type="password" inputMode="numeric" autoComplete="off" autoFocus maxLength={8} value={pin} disabled={busy}
              onChange={(e) => setPin(e.target.value.replace(/\D/g, ""))}
              onKeyDown={(e) => { if (e.key === "Enter" && pin.length >= 4 && !busy) go(); }} aria-label={t("operatorPin")} />
          </label>
        )}
        {step && <p className="muted" role="status">{t(stepKeys[step])}</p>}
        {error && <div className="note err" role="alert"><div>{error}</div></div>}
      </div>
      <footer>
        <button ref={stay} onClick={onClose} disabled={busy}>{t("stayBooth")}</button>
        {windowStuck && <button onClick={() => { void restore().catch((e) => setError(toAppError(e).message)); }} disabled={busy}>{t("continueStudio")}</button>}
        <button className="primary" onClick={go} disabled={busy || (needPin && pin.length < 4)}>{busy ? t("working") : windowStuck ? t("tryAgain") : label}</button>
      </footer>
    </Modal>
  );
}
