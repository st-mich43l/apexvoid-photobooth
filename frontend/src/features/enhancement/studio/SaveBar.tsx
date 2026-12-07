import { useT } from "../../../app/state";
import { ErrorNote } from "../../../shared/ui";
import type { useEnhancementDraft } from "./useEnhancementDraft";

export function SaveBar({ draft, guestChoice, onApply }: { draft: ReturnType<typeof useEnhancementDraft>; guestChoice: boolean; onApply: () => void }) {
  const { t } = useT();
  return (
    <div className="es-save">
      <ErrorNote error={draft.error} onClose={draft.clearError} />
      {draft.conflict && <div className="note warn" role="alert">
        <div>{t("esConflict")}
          <div className="row tight">
            <button type="button" onClick={draft.revert}>{t("esUseSaved")}</button>
            <button type="button" onClick={draft.keepDraft}>{t("esKeepDraft")}</button>
          </div>
        </div>
      </div>}
      {guestChoice && <p className="small warn-text">{t("esGuestChoice")}</p>}
      <p className={`small ${draft.dirty ? "warn-text" : "muted"}`} role="status">{draft.dirty ? t("esUnsaved") : t("esSaved")}</p>
      <div className="es-save-actions">
        <button type="button" onClick={draft.revert} disabled={!draft.dirty || draft.saving}>{t("esRevert")}</button>
        <button type="button" className="primary" onClick={onApply} disabled={!draft.dirty || draft.saving || draft.conflict}>{draft.saving ? t("esSaving") : t("esApply")}</button>
      </div>
    </div>
  );
}
