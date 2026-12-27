import { useEffect, useState, type CSSProperties } from "react";
import { Icon } from "./icons";
import { useReducedMotion } from "./useReducedMotion";

/** A looping GIF that respects prefers-reduced-motion: with reduced motion it shows the still thumbnail and a play
 *  button, and the GIF only loops after the person asks for it. A GIF that cannot be loaded disappears quietly. */
export function GifPlayer({ src, still, alt, playLabel, stopLabel, aspect, className = "", onFailed }: {
  src: string; still: string; alt: string; playLabel: string; stopLabel: string; aspect?: number; className?: string; onFailed?: () => void;
}) {
  const reduced = useReducedMotion();
  const [playing, setPlaying] = useState(false);
  const [failed, setFailed] = useState(false);
  useEffect(() => { setPlaying(false); setFailed(false); }, [src]);
  if (failed) return null;
  const moving = !reduced || playing;
  const fail = () => { setFailed(true); onFailed?.(); };
  return (
    <div className={`gif-player ${className}`} data-motion={moving ? "on" : "still"} style={aspect ? ({ "--ar": aspect } as CSSProperties) : undefined}>
      <img src={moving ? src : still} alt={alt} decoding="async" draggable={false} onError={fail} />
      {reduced && (
        <button type="button" className="gif-toggle" aria-label={playing ? stopLabel : playLabel} aria-pressed={playing} onClick={() => setPlaying((v) => !v)}>
          <Icon name={playing ? "stop" : "play"} size={22} />
        </button>
      )}
    </div>
  );
}
