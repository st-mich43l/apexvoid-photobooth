import { useT } from "../../../app/state";
import type { BeautySettings } from "../../../shared/types";
import type { TranslationKey } from "../../../shared/i18n";
import { Badge } from "../../../shared/ui";
import { beautyIsCustomized, beautyProfiles, type BeautyProfileId } from "../presets";
import type { useStudioRuntime, RuntimeState } from "./useStudioData";
import type { Drag } from "./StyleControls";

export const profileKey = (p: string) => `beauty${p.charAt(0).toUpperCase()}${p.slice(1)}` as TranslationKey;
const runtimeKey: Record<RuntimeState, TranslationKey> = { loading: "esRuntimeInit", initializing: "esRuntimeInit", ready: "esRuntimeReady", unavailable: "esRuntimeUnavailable", error: "esRuntimeError" };
export const runtimeLabel = runtimeKey;
const sliders = [["smoothing", "beautySmoothing"], ["toneBalance", "beautyTone"], ["illumination", "beautyLight"], ["texturePreservation", "beautyTexture"], ["rednessCorrection", "beautyRedness"]] as const;

/** Skin enhancement, independent of the colour style. "Off" can always be chosen, whatever state the runtime is in. */
export function BeautyControls({ value, onChange, runtime, drag }: { value: BeautySettings; onChange: (b: BeautySettings) => void; runtime: ReturnType<typeof useStudioRuntime>; drag: Drag }) {
  const { t, tf } = useT();
  const ready = runtime.state === "ready";
  const down = runtime.state === "unavailable" || runtime.state === "error";
  const customized = value.enabled && beautyIsCustomized(value);
  const name = t(profileKey(value.profile));
  return (
    <details className="es-group" open>
      <summary><span>{t("beautyTitle")}</span><span className="muted small">{customized ? tf("beautyCustomizedProfile", { profile: name }) : name}</span></summary>
      <p className="es-runtime" role="status">
        <Badge kind="warn">{t("beautyExperimental")}</Badge>
        <Badge kind={ready ? "ok" : down ? "err" : "info"}>{t(runtimeKey[runtime.state])}</Badge>
        {down && <button type="button" onClick={() => { void runtime.recheck(); }}>{t("beautyRecheck")}</button>}
      </p>
      {down && <p className="warn-text small">{value.enabled ? t("beautyOnButUnavailable") : t("esBeautyDown")}</p>}
      <div className="es-seg" role="radiogroup" aria-label={t("beautyProfile")}>
        {(Object.keys(beautyProfiles) as BeautyProfileId[]).map((id) => (
          <button key={id} type="button" role="radio" aria-checked={value.profile === id} className={value.profile === id ? "on" : ""}
            disabled={id !== "off" && !ready && value.profile !== id} onClick={() => onChange({ ...beautyProfiles[id] })}>{t(profileKey(id))}</button>
        ))}
      </div>
      {sliders.map(([key, label]) => {
        const percent = Math.round(value[key] * 100);
        return (
          <label key={key} className="es-slider">{t(label)}
            <span className="enh-range">
              <input type="range" min={0} max={100} step={1} value={percent} disabled={!value.enabled || down} aria-label={t(label)} aria-valuetext={`${percent}%`}
                onPointerDown={drag.start} onPointerUp={drag.end} onPointerCancel={drag.end} onBlur={drag.end}
                onChange={(e) => onChange({ ...value, [key]: Number(e.target.value) / 100 })} />
              <output>{percent}%</output>
            </span>
          </label>
        );
      })}
      <label className="check"><input type="checkbox" checked={value.protectSkinColors} disabled={!value.enabled || down} onChange={(e) => onChange({ ...value, protectSkinColors: e.target.checked })} /> {t("beautyProtect")}</label>
      <button type="button" disabled={!customized} onClick={() => onChange({ ...beautyProfiles[value.profile as BeautyProfileId] })}>{tf("esResetProfile", { profile: name })}</button>
    </details>
  );
}
