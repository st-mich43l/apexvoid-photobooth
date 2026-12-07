import { useApp, useT } from "../../../app/state";
import type { EnhancementPreset, StudioLook } from "../../../shared/types";
import { StateBlock } from "../../studio/operator/parts";
import { PreviewImage } from "../PreviewImage";
import { presetDescription, presetName, type ListState } from "../presets";

export interface Drag { start: () => void; end: () => void }

export function StyleControls({ draft, onChange, presets, state, onRetry, source, drag }: {
  draft: StudioLook; onChange: (p: Partial<StudioLook>) => void; presets: EnhancementPreset[]; state: ListState; onRetry: () => void;
  source: string | null; drag: Drag;
}) {
  const { settings, libraryVersion } = useApp();
  const { t, tf } = useT();
  const language = settings?.language;
  const selected = presets.find((p) => p.id === draft.defaultPresetId);
  const percent = Math.round(draft.defaultIntensity * 100);
  const original = draft.defaultPresetId === "original";
  const standard = selected ? Math.round(selected.defaultIntensity * 100) : null;
  return (
    <details className="es-group" open>
      <summary><span>{t("esColour")}</span><span className="muted small">{!draft.enabled ? t("enhOff") : selected ? presetName(selected, language) : draft.defaultPresetId}</span></summary>
      <label className="check"><input type="checkbox" role="switch" checked={draft.enabled} onChange={(e) => onChange({ enabled: e.target.checked })} /> {t("esColourEnable")}</label>
      {state === "loading" && <StateBlock kind="loading">{t("enhListLoading")}</StateBlock>}
      {state === "error" && <StateBlock kind="error" action={<button type="button" onClick={onRetry}>{t("tryAgain")}</button>}>{t("enhListFailed")}</StateBlock>}
      {state === "ready" && !selected && <p className="warn-text small">{t("enhUnavailable")}</p>}
      <div className="es-styles" role="radiogroup" aria-label={t("enhStyle")}>
        {presets.map((p) => {
          const on = p.id === draft.defaultPresetId;
          return (
            <button key={p.id} type="button" role="radio" aria-checked={on} className={`es-style${on ? " on" : ""}`} title={presetDescription(p, language)}
              onClick={() => onChange(p.id === "original" ? { defaultPresetId: p.id } : { defaultPresetId: p.id, enabled: true })}>
              {source && <PreviewImage preset={p.id} intensity={p.id === "original" ? 1 : p.defaultIntensity} width={240} source={source} alt="" revision={libraryVersion} />}
              <span>{presetName(p, language)}</span>
            </button>
          );
        })}
      </div>
      <p className="muted small">{t("esThumbHint")}</p>
      <label className="es-slider">{t("enhIntensity")}
        <span className="enh-range">
          <input type="range" min={0} max={100} step={1} value={percent} disabled={!draft.enabled || original} aria-label={t("enhIntensity")} aria-valuetext={`${percent}%`}
            onPointerDown={drag.start} onPointerUp={drag.end} onPointerCancel={drag.end} onBlur={drag.end}
            onChange={(e) => onChange({ defaultIntensity: Number(e.target.value) / 100 })} />
          <output>{percent}%</output>
        </span>
      </label>
      <button type="button" disabled={standard === null || original || percent === standard} onClick={() => selected && onChange({ defaultIntensity: selected.defaultIntensity })}>
        {tf("esResetStyle", { percent: standard ?? percent })}
      </button>
    </details>
  );
}
