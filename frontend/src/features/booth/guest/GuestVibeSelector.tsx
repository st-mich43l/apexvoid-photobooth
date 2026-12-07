import { translate } from "../../../shared/i18n";
import { Icon } from "../../../shared/icons";
import { MediaImage } from "../../../shared/MediaImage";
import type { GuestLook } from "../../../shared/types";
import { lookHint, lookName } from "./looks";

/** Large cards, one per approved look, each showing the same sample rendered by the real engine. No sliders, no lists. */
export function GuestVibeSelector({ looks, selected, onSelect, cardUrl, language, disabled }:
  { looks: readonly GuestLook[]; selected: string; onSelect: (id: string) => void; cardUrl: (lookId: string) => string; language?: string; disabled?: boolean }) {
  return (
    <div className="g-vibes" role="radiogroup" aria-label={translate(language, "vibeTitle")} data-count={looks.length}>
      {looks.map((l) => {
        const on = l.id === selected, name = lookName(l, language), hint = lookHint(l, language), src = cardUrl(l.id);
        return (
          <button key={l.id} type="button" role="radio" aria-checked={on} aria-label={hint ? `${name} — ${hint}` : name} data-look={l.id}
            className={`g-vibe ${on ? "on" : ""}`} disabled={disabled} onClick={() => onSelect(l.id)}>
            <span className="g-vibe-img">
              <MediaImage src={src} alt="" revision={src} manualRetry={false} />
              {on && <span className="g-vibe-check" aria-hidden="true"><Icon name="check" size={22} /></span>}
            </span>
            <span className="g-vibe-name">{name}</span>
            <span className="g-vibe-hint">{hint}</span>
          </button>
        );
      })}
    </div>
  );
}
