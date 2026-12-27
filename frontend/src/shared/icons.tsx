import type { ReactNode } from "react";

/** One consistent line-icon set (24px grid, 1.7 stroke) so the UI does not depend on font glyphs or emoji. */
const PATHS: Record<string, ReactNode> = {
  fullscreen: <path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5" />,
  fullscreenExit: <path d="M9 4v5H4M15 4v5h5M20 15h-5v5M4 15h5v5" />,
  dashboard: <><rect x="3.5" y="3.5" width="7" height="8" rx="2" /><rect x="13.5" y="3.5" width="7" height="5" rx="2" /><rect x="13.5" y="11.5" width="7" height="9" rx="2" /><rect x="3.5" y="14.5" width="7" height="6" rx="2" /></>,
  camera: <><path d="M4 8.5A2.5 2.5 0 0 1 6.5 6h1.2l1.1-1.6A1.5 1.5 0 0 1 10 3.8h4a1.5 1.5 0 0 1 1.2.6L16.3 6h1.2A2.5 2.5 0 0 1 20 8.5v8a2.5 2.5 0 0 1-2.5 2.5h-11A2.5 2.5 0 0 1 4 16.5z" /><circle cx="12" cy="12.5" r="3.6" /></>,
  photo: <><rect x="3.5" y="4.5" width="17" height="15" rx="3" /><circle cx="9" cy="10" r="1.7" /><path d="m4 17 4.6-4.4a1.6 1.6 0 0 1 2.2 0L14 15.5l1.6-1.5a1.6 1.6 0 0 1 2.2 0L20.5 17" /></>,
  video: <><rect x="3.5" y="6" width="12.5" height="12" rx="3" /><path d="m16 10.5 4.2-2.4a.8.8 0 0 1 1.2.7v6.4a.8.8 0 0 1-1.2.7L16 13.5" /></>,
  gallery: <><rect x="3.5" y="3.5" width="7.2" height="7.2" rx="2" /><rect x="13.3" y="3.5" width="7.2" height="7.2" rx="2" /><rect x="3.5" y="13.3" width="7.2" height="7.2" rx="2" /><rect x="13.3" y="13.3" width="7.2" height="7.2" rx="2" /></>,
  frames: <><rect x="6" y="2.8" width="12" height="18.4" rx="2.4" /><rect x="8.6" y="5.4" width="6.8" height="3.4" rx="1" /><rect x="8.6" y="10.3" width="6.8" height="3.4" rx="1" /><rect x="8.6" y="15.2" width="6.8" height="3.4" rx="1" /></>,
  printer: <><path d="M7 9V4.5h10V9" /><rect x="3.5" y="9" width="17" height="8" rx="2.4" /><rect x="7" y="14" width="10" height="6" rx="1.4" /><circle cx="17.2" cy="11.8" r=".7" /></>,
  settings: <><path d="M4 7h9M17 7h3M4 17h3M11 17h9" /><circle cx="15" cy="7" r="2.2" /><circle cx="9" cy="17" r="2.2" /></>,
  shooting: <><path d="M4 8V5.5A1.5 1.5 0 0 1 5.5 4H8M16 4h2.5A1.5 1.5 0 0 1 20 5.5V8M20 16v2.5a1.5 1.5 0 0 1-1.5 1.5H16M8 20H5.5A1.5 1.5 0 0 1 4 18.5V16" /><rect x="8" y="8.5" width="8" height="7" rx="1" /></>,
  diagnostics: <path d="M3.5 12h4l2.2-6 4.2 12 2.4-6h4.2" />,
  storage: <><path d="M5.5 14 7.6 5.9A2 2 0 0 1 9.5 4.5h5a2 2 0 0 1 1.9 1.4L18.5 14" /><rect x="3.5" y="14" width="17" height="6" rx="2.2" /><circle cx="17" cy="17" r=".8" /></>,
  enhance: <><path d="M4 7h7M15 7h5M4 12h11M19 12h1M4 17h3M11 17h9" /><circle cx="13" cy="7" r="2" /><circle cx="17" cy="12" r="2" /><circle cx="9" cy="17" r="2" /></>,
  sparkle: <path d="M12 3.5l1.9 5.1 5.1 1.9-5.1 1.9L12 17.5l-1.9-5.1L5 10.5l5.1-1.9zM18.5 15.5l.8 2.1 2.1.8-2.1.8-.8 2.1-.8-2.1-2.1-.8 2.1-.8z" />,
  upload: <><path d="M12 15.5V4.5M7.6 8.6 12 4.2l4.4 4.4" /><path d="M4.5 14.5v3A2.5 2.5 0 0 0 7 20h10a2.5 2.5 0 0 0 2.5-2.5v-3" /></>,
  play: <path d="M8 5.6v12.8a.9.9 0 0 0 1.4.8l10-6.4a.9.9 0 0 0 0-1.5l-10-6.4A.9.9 0 0 0 8 5.6z" />,
  stop: <rect x="6.5" y="6.5" width="11" height="11" rx="2" />,
  prepare: <><rect x="4.5" y="3.5" width="15" height="17" rx="2.5" /><path d="m8.2 9 1.3 1.3L12 7.8M8.2 15l1.3 1.3L12 13.8M14 9.2h2.6M14 15.2h2.6" /></>,
  tools: <path d="M14.5 6.2a4 4 0 0 0-5.2 5.2L4.5 16.2a1.8 1.8 0 0 0 2.6 2.6l4.8-4.8a4 4 0 0 0 5.2-5.2l-2.4 2.4-2.1-.5-.5-2.1z" />,
  refresh: <><path d="M4.5 12a7.5 7.5 0 0 1 12.9-5.2L20 9.5" /><path d="M20 4.5v5h-5" /></>,
  folder: <path d="M3.5 7.5A2 2 0 0 1 5.5 5.5h4l2 2h7a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />,
  check: <path d="m5 12.5 4.4 4.4L19 7.2" />,
  back: <path d="M14.5 5.5 8 12l6.5 6.5" />,
  retake: <><path d="M4.5 12a7.5 7.5 0 0 1 12.9-5.2L20 9.5" /><path d="M20 4.5v5h-5" /><path d="M19.5 12a7.5 7.5 0 0 1-12.9 5.2L4 14.5" /><path d="M4 19.5v-5h5" /></>,
  home: <><path d="M4 11.2 12 4.5l8 6.7" /><path d="M6 10v8.5A1.5 1.5 0 0 0 7.5 20h9a1.5 1.5 0 0 0 1.5-1.5V10" /></>,
  arrow: <path d="M5 12h14M13.5 6.5 19 12l-5.5 5.5" />,
  chevdown: <path d="m6.5 9.5 5.5 5.5 5.5-5.5" />,
  swap: <><path d="M5 8h13M14.5 4.5 18 8l-3.5 3.5" /><path d="M19 16H6M9.5 12.5 6 16l3.5 3.5" /></>,
  more: <><circle cx="5.5" cy="12" r="1.2" /><circle cx="12" cy="12" r="1.2" /><circle cx="18.5" cy="12" r="1.2" /></>,
  copy: <><rect x="8.5" y="8.5" width="11" height="11" rx="2.2" /><path d="M15.5 8.5V6.7a2.2 2.2 0 0 0-2.2-2.2H6.7a2.2 2.2 0 0 0-2.2 2.2v6.6a2.2 2.2 0 0 0 2.2 2.2h1.8" /></>,
  export: <><path d="M12 4.5v11M7.6 11.1 12 15.5l4.4-4.4" /><path d="M4.5 15.5v2A2.5 2.5 0 0 0 7 20h10a2.5 2.5 0 0 0 2.5-2.5v-2" /></>,
  trash: <><path d="M4.5 7h15M9.5 7V5.2c0-.7.5-1.2 1.2-1.2h2.6c.7 0 1.2.5 1.2 1.2V7" /><path d="m6.5 7 .8 11.3A2 2 0 0 0 9.3 20h5.4a2 2 0 0 0 2-1.7L17.5 7" /></>,
  info: <><circle cx="12" cy="12" r="8.5" /><path d="M12 11v5.2M12 7.8v.1" /></>,
  chevright: <path d="m9.5 6.5 5.5 5.5-5.5 5.5" />,
  exit: <><path d="M10 4.5H6.5A2.5 2.5 0 0 0 4 7v10a2.5 2.5 0 0 0 2.5 2.5H10M15 8l4 4-4 4M19 12H9.5" /></>,
};

export function Icon({ name, size = 20, className }: { name: keyof typeof PATHS | string; size?: number; className?: string }) {
  return (
    <svg className={`icon ${className ?? ""}`} width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">{PATHS[name]}</svg>
  );
}
