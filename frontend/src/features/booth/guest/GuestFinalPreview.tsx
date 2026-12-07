import { translate, type TranslationKey } from "../../../shared/i18n";
import type { CompositionPreview } from "../../../shared/types";
import { Fit, GuestMessage, LoadingState, PrimaryAction, SecondaryAction } from "./parts";

export type PreviewState = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; preview: CompositionPreview; url: string };

const notices: Partial<Record<CompositionPreview["status"], TranslationKey>> = { color_only: "finalColorOnly", no_face: "finalNoFace", unprocessed: "finalUnprocessed" };

/** The finished picture before anything is saved. "Looks good" stores exactly this image. */
export function GuestFinalPreview({ state, language, busy, onConfirm, onBack, onRetry, onSkip, onChangeLook }:
  { state: PreviewState; language?: string; busy: boolean; onConfirm: () => void; onBack: () => void; onRetry: () => void; onSkip?: () => void; onChangeLook?: () => void }) {
  const t = (k: TranslationKey) => translate(language, k);
  const notice = state.kind === "ready" ? notices[state.preview.status] : undefined;
  return (
    <>
      <div className="g-final">
        <div className="g-final-head"><h2>{t("finalTitle")}</h2><p>{t("finalHint")}</p></div>
        {notice && <GuestMessage kind="warn">{t(notice)}</GuestMessage>}
        {state.kind === "loading" && <LoadingState>{t("finalMaking")}</LoadingState>}
        {state.kind === "failed" && (
          <div className="g-center" role="alert">
            <p>{t("finalFailed")}</p>
            <SecondaryAction onClick={onRetry}>{t("tryAgain")}</SecondaryAction>
            {onSkip && <SecondaryAction disabled={busy} onClick={onSkip}>{t("finalSkip")}</SecondaryAction>}
          </div>
        )}
        {state.kind === "ready" && <div className="g-final-media"><Fit className="g-paper" src={state.url} alt={t("finalAlt")} /></div>}
      </div>
      <div className="g-actions">
        <SecondaryAction icon="back" disabled={busy} onClick={onBack}>{t("finalBack")}</SecondaryAction>
        {onChangeLook && <SecondaryAction icon="swap" disabled={busy} onClick={onChangeLook}>{t("changeVibe")}</SecondaryAction>}
        <PrimaryAction icon="check" disabled={busy || state.kind !== "ready"} onClick={onConfirm}>{t("finalConfirm")}</PrimaryAction>
      </div>
    </>
  );
}
