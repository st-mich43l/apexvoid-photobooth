import { useCallback, useEffect, useState } from "react";
import { Booth } from "../features/booth/Booth";
import { Studio } from "../features/studio/Studio";
import { api, toAppError } from "../shared/api";
import { useApp } from "./state";

export default function App() {
  const { boot, toast } = useApp();
  // The backend remembers Booth Mode, so reloading the page cannot leave it.
  const [mode, setMode] = useState<"studio" | "booth">(() => (boot.booth || window.location.hash.startsWith("#booth") ? "booth" : "studio"));
  const fail = useCallback((e: unknown) => toast(toAppError(e).message, "err"), [toast]);

  // a #booth deep link starts on the guest screen: restrict it too
  useEffect(() => { if (mode === "booth") api.enterBooth().catch(fail); }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // the guest screen appears only once the backend is restricted
  const enter = () => { api.enterBooth().then(() => setMode("booth")).catch(fail); };

  return mode === "booth" ? <Booth onExited={() => setMode("studio")} /> : <Studio onBooth={enter} />;
}
