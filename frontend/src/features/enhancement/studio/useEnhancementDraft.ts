import { useCallback, useEffect, useRef, useState } from "react";
import { useApp } from "../../../app/state";
import { api, toAppError, type AppError } from "../../../shared/api";
import type { StudioLook } from "../../../shared/types";
import { enhancementOf } from "../presets";
import { lookOf, sameLook } from "./look";

/**
 * Three things, kept apart:
 *  - saved: what the booth settings say now (new sessions use this);
 *  - draft: what is being tried in the studio; nothing leaves the screen until Apply;
 *  - base: the saved look the draft started from. Apply is refused if the settings have moved on since.
 * A clean draft follows changes made elsewhere. A dirty one is kept, and the operator chooses.
 */
export function useEnhancementDraft() {
  const { settings, setSettings } = useApp();
  const saved = lookOf(settings);
  const savedKey = JSON.stringify(saved);
  const [{ base, draft }, set] = useState({ base: saved, draft: saved });
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<AppError | null>(null);
  const flight = useRef(false);

  useEffect(() => {
    set((s) => {
      if (sameLook(s.base, saved)) return s;
      if (sameLook(s.draft, s.base) || sameLook(s.draft, saved)) return { base: saved, draft: saved };
      return s; // dirty and the saved look moved: a conflict, resolved by the operator
    });
  }, [savedKey]); // eslint-disable-line react-hooks/exhaustive-deps

  const dirty = !sameLook(draft, saved);
  const conflict = dirty && !sameLook(base, saved);

  const change = useCallback((patch: Partial<StudioLook>) => { setError(null); set((s) => ({ ...s, draft: { ...s.draft, ...patch } })); }, []);
  const revert = () => { setError(null); set({ base: saved, draft: saved }); };
  /** After a conflict: keep what was edited, and let Apply replace the newer saved look. */
  const keepDraft = () => set((s) => ({ ...s, base: saved }));

  const adopt = (look: StudioLook) => setSettings((s) => ({ ...s, enhancement: { ...enhancementOf(s), ...look } }));

  const apply = async (): Promise<boolean> => {
    if (flight.current) return false;
    flight.current = true; setSaving(true); setError(null);
    try {
      const sent = draft;
      const result = await api.applyStudioLook(base, sent);
      if (result.conflict) { adopt(result.saved); return false; }
      if (result.settings) setSettings(result.settings); else adopt(result.saved);
      set((s) => ({ base: result.saved, draft: sameLook(s.draft, sent) ? result.saved : s.draft }));
      return true;
    } catch (e) {
      setError(toAppError(e)); // the draft stays exactly as it was
      return false;
    } finally {
      flight.current = false; setSaving(false);
    }
  };

  return { draft, saved, dirty, conflict, saving, error, clearError: () => setError(null), change, revert, keepDraft, apply };
}
