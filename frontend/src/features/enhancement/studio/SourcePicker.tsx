import { useCallback, useEffect, useRef, useState } from "react";
import { useApp, useT } from "../../../app/state";
import { api } from "../../../shared/api";
import { when as formatWhen } from "../../../shared/format";
import type { EnhancementSource } from "../../../shared/types";
import { safely } from "../presets";

const PAGE = 12, MOST = 60;

/** Which photo is being worked on. It changes only when the operator chooses: a new capture never replaces it. */
export function SourcePicker({ source, onSource }: { source: string | null; onSource: (s: string) => void }) {
  const { mediaUrl, settings, toast } = useApp();
  const { t, tf } = useT();
  const [list, setList] = useState<EnhancementSource[]>([]);
  const [limit, setLimit] = useState(PAGE);
  const [failed, setFailed] = useState(false);
  const run = useRef(0);
  const load = useCallback(async () => {
    const id = ++run.current;
    try {
      const rows = await safely(() => api.listEnhancementSources(limit));
      if (run.current === id) { setList((rows ?? []).filter((r) => r.kind === "photo")); setFailed(false); }
    } catch {
      if (run.current === id) setFailed(true);
    }
  }, [limit]);
  useEffect(() => { void load(); return () => { run.current++; }; }, [load]);

  const latest = async () => {
    try {
      const s = await safely(() => api.resolveEnhancementSource("latest"));
      onSource(s.id);
      void load();
    } catch {
      toast(t("esNoPhotos"), "err");
    }
  };
  const when = (s: EnhancementSource) => (s.capturedAt ? formatWhen(s.capturedAt, settings?.language) : s.id);
  const selected = list.find((s) => s.id === source);
  const label = source === "sample" ? t("esSampleCurrent") : selected ? tf("esPhotoCurrent", { when: when(selected), width: selected.width ?? 0, height: selected.height ?? 0 }) : source ? t("esPhotoOlder") : t("esChoosing");

  return (
    <div className="es-sources">
      <div className="es-seg">
        <button type="button" className={source === "sample" ? "on" : ""} aria-pressed={source === "sample"} onClick={() => onSource("sample")}>{t("esSample")}</button>
        <button type="button" onClick={() => { void latest(); }}>{t("esLatest")}</button>
        <button type="button" onClick={() => { void load(); }}>{t("esRefresh")}</button>
      </div>
      <div className="es-strip" role="radiogroup" aria-label={t("esRecent")}>
        {list.map((s) => (
          <button key={s.id} type="button" role="radio" aria-checked={s.id === source} aria-label={tf("esPhotoOption", { when: when(s) })} title={when(s)}
            className={s.id === source ? "on" : ""} onClick={() => onSource(s.id)}>
            <img src={mediaUrl(s.id, "thumb")} alt="" loading="lazy" />
          </button>
        ))}
        {list.length >= limit && limit < MOST && <button type="button" className="es-more" onClick={() => setLimit((n) => Math.min(MOST, n + PAGE * 2))}>{t("esMore")}</button>}
      </div>
      <p className="es-current muted small" aria-live="polite">{failed ? t("esListFailed") : label}</p>
    </div>
  );
}
