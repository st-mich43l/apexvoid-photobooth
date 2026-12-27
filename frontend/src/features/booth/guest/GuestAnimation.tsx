import { GifPlayer } from "../../../shared/GifPlayer";
import { translate } from "../../../shared/i18n";
import type { AnimationState } from "../../../shared/types";

/** The guest's boomerang GIF on the result screen. The finished picture stays the main thing: this is a small card beside
 *  or below it. "making" is a quiet line; "off" and "unavailable" show nothing at all (the reason is in the log). */
export function GuestAnimation({ state, mediaUrl, language }: { state: AnimationState | null; mediaUrl: (id: string, kind: "preview" | "thumb") => string; language?: string }) {
  if (!state) return null;
  const t = (key: Parameters<typeof translate>[1]) => translate(language, key);
  if (state.state === "making") return <p className="g-gif-making" role="status">{t("gifMaking")}</p>;
  if (state.state !== "ready" || !state.mediaId) return null;
  const aspect = state.width && state.height ? state.width / state.height : undefined;
  return (
    <figure className="g-gif" aria-label={t("gifReady")}>
      <GifPlayer src={mediaUrl(state.mediaId, "preview")} still={mediaUrl(state.mediaId, "thumb")} alt={t("gifAlt")} aspect={aspect}
        playLabel={t("gifPlay")} stopLabel={t("gifStill")} />
      <figcaption>{t("gifReady")}</figcaption>
    </figure>
  );
}
