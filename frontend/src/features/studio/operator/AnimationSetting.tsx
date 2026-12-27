import { useEffect, useState } from "react";
import { api } from "../../../shared/api";
import { useApp, useT } from "../../../app/state";
import type { AnimationSupport } from "../../../shared/types";
import { usePatchSettings } from "./usePatchSettings";

/** GIF-1: the operator's switch for the boomerang GIF. It is off by default; it is disabled with the reason when the
 *  GIF encoder (the FFmpeg the app already uses for video) cannot be found, and photos work the same either way. */
export function AnimationSetting({ patch, busy }: { patch: ReturnType<typeof usePatchSettings>["patch"]; busy: boolean }) {
  const { settings } = useApp();
  const { t } = useT();
  const enabled = !!settings.animation?.enabled;
  const [support, setSupport] = useState<AnimationSupport | null>(null);
  // the encoder may be installed or removed while Studio is open: ask again when the setting or the FFmpeg path changes
  useEffect(() => {
    let alive = true;
    Promise.resolve(api.animationSupport()).then((s) => { if (alive) setSupport(s ?? null); }).catch(() => { if (alive) setSupport(null); });
    return () => { alive = false; };
  }, [enabled, settings.ffmpegPath]);
  const missing = support !== null && !support.available;
  const reason = missing ? (support?.reason === "ffmpeg" ? t("gifNeedsFfmpeg") : t("gifUnavailable")) : "";
  return (
    <div className="quick-gif">
      <label className="check">
        <input type="checkbox" aria-describedby="gif-setting-help" checked={enabled && !missing} disabled={busy || missing}
          onChange={(e) => patch({ animation: { enabled: e.target.checked } }, e.target.checked ? t("gifEnabledSaved") : t("gifDisabledSaved"))} /> {t("gifSettingTitle")}
      </label>
      <p className="muted small" id="gif-setting-help">{t("gifSettingHelp")}</p>
      {missing && <p className="note warn small" role="status">{reason}</p>}
    </div>
  );
}
