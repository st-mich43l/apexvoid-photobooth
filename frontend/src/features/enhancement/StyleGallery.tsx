import { useApp, useT } from "../../app/state";
import { Modal } from "../../shared/ui";
import { StateBlock } from "../studio/operator/parts";
import type { BeautySettings, EnhancementPreset } from "../../shared/types";
import { PreviewImage } from "./PreviewImage";
import { presetDescription, presetName, type ListState, type PreviewSource } from "./presets";

/** Pick a photo style by looking at it: every tile is the same photo rendered by the real engine at the current intensity. */
export function StyleGallery({ presets, state, onRetry, selectedId, intensity, source, onSource, hasPhoto, beauty, onSelect, onClose }: {
  presets: EnhancementPreset[]; state: ListState; onRetry: () => void; selectedId: string; intensity: number;
  source: PreviewSource; onSource: (s: "sample" | "latest") => void; hasPhoto: boolean; beauty?: BeautySettings; onSelect: (p: EnhancementPreset) => void; onClose: () => void;
}) {
  const { settings } = useApp();
  const { t } = useT();
  const language = settings?.language;
  const builtins = presets.filter((p) => p.builtin), custom = presets.filter((p) => !p.builtin);
  const tile = (p: EnhancementPreset) => {
    const on = p.id === selectedId;
    return (
      <button key={p.id} type="button" role="radio" aria-checked={on} className={`enh-tile${on ? " on" : ""}`} onClick={() => onSelect(p)} title={presetDescription(p, language)}>
        <PreviewImage preset={p.id} intensity={p.id === "original" ? 1 : intensity} width={320} source={source} alt="" beauty={beauty} />
        <span className="enh-tile-name">{presetName(p, language)}{on && <span className="enh-tile-badge">{t("enhStyleSelected")}</span>}</span>
      </button>
    );
  };
  return (
    <Modal title={t("enhDialogTitle")} onClose={onClose} wide>
      <div className="modal-body enh-gallery">
        <p className="muted small">{t("enhDialogHint")}</p>
        {state === "loading" && <StateBlock kind="loading">{t("enhListLoading")}</StateBlock>}
        {state === "error" && <StateBlock kind="error" action={<button onClick={onRetry}>{t("tryAgain")}</button>}>{t("enhListFailed")}</StateBlock>}
        {state === "ready" && <>
          <div role="radiogroup" aria-label={t("enhStyle")} className="enh-tiles">{builtins.map(tile)}</div>
          {custom.length > 0 && <>
            <h4>{t("enhCustomGroup")}</h4>
            <div role="radiogroup" aria-label={t("enhCustomGroup")} className="enh-tiles">{custom.map(tile)}</div>
          </>}
        </>}
        {hasPhoto && <label className="check small"><input type="checkbox" checked={source !== "sample"} onChange={(e) => onSource(e.target.checked ? "latest" : "sample")} /> {t("enhPreviewLatest")}</label>}
      </div>
      <footer><button className="primary" onClick={onClose} autoFocus>{t("enhDone")}</button></footer>
    </Modal>
  );
}
