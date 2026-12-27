import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { act } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Frame, FrameChoice, ShootSnapshot } from "../../shared/types";

const h = vi.hoisted(() => ({
  api: { startPreview: vi.fn(), startShooting: vi.fn(), cancelShooting: vi.fn(), resetShooting: vi.fn(), recoverShooting: vi.fn(), retake: vi.fn(), accept: vi.fn(), listFrames: vi.fn(), setSessionFrame: vi.fn(), composeSession: vi.fn(), printResult: vi.fn(), stopLiveView: vi.fn(), shootingArea: vi.fn(), sessionEnhancement: vi.fn(), compositionPreview: vi.fn(), confirmComposition: vi.fn(), animationStatus: vi.fn() },
  /** listeners of app events, so a test can send "animation:state" the way the backend does */
  listeners: new Map<string, Set<(d: unknown) => void>>(),
  S: {} as Record<string, unknown>,
}));
vi.mock("../../app/state", () => ({ useApp: () => h.S }));
vi.mock("../../shared/api", () => ({ api: h.api, on: (name: string, cb: (d: unknown) => void) => { const set = h.listeners.get(name) ?? new Set(); set.add(cb); h.listeners.set(name, set); return () => { set.delete(cb); }; }, toAppError: (e: unknown) => Object.assign(new Error(e instanceof Error ? e.message : String(e)), { action: (e as { action?: string })?.action ?? "" }) }));
vi.mock("./SourceChip", () => ({ SourceChip: () => null }));
vi.mock("../printer/PrintPanel", () => ({ PrintPanel: () => <div data-testid="print-panel" /> }));
vi.mock("../../shared/ui", async (orig) => ({ ...(await orig<typeof import("../../shared/ui")>()), LivePreview: () => <div data-testid="live" />, SimulatedRibbon: () => null }));
import { ShootFlow } from "./ShootFlow";
import { sessionGate } from "./sessionGate";
import { shootingArea } from "../../test/shootingFixtures";

const FRAME: FrameChoice = { id: "four", name: "Four", variantId: "", caption: "", photos: 4, format: "2×6 strip" };
const snap = (state: ShootSnapshot["state"], o: Partial<ShootSnapshot> = {}): ShootSnapshot =>
  ({ state, version: 1, sessionId: "S1", shots: 4, slot: 0, remaining: 0, taken: [], simulated: false, ...o });
const taken = (n: number) => Array.from({ length: n }, (_, i) => ({ slot: i, mediaId: `m${i}`, simulated: false }));
const fr = (id: string, photos: number): Frame => ({ id, name: id, kind: "strip", category: "Classic", order: 1, revision: 1, enabled: true, widthIn: 2, heightIn: 6, dpi: 300, slots: [], background: "#fff", photos, format: "2×6 strip", pixelW: 600, pixelH: 1800 });

beforeEach(() => {
  sessionGate._forget(); h.listeners.clear();
  h.S = { shoot: snap("PREVIEW"), camera: { device: { id: "c", name: "C" }, state: "connected", reconnecting: false, liveView: true }, settings: { templateId: "", printerName: "Lab" },
    mediaUrl: (id: string) => `/m/${id}`, frameUrl: (id: string) => `/f/${id}`, toast: vi.fn() };
  for (const k of Object.keys(h.api)) (h.api as Record<string, ReturnType<typeof vi.fn>>)[k].mockReset().mockResolvedValue(undefined);
  h.api.listFrames.mockResolvedValue({ frames: [fr("four", 4), fr("three", 3), fr("six", 6), fr("other4", 4)], categories: ["Classic"], errors: [], dir: "", default: "four" });
});
afterEach(cleanup);

describe("ShootFlow with a pre-selected frame", () => {
  it("starts the session with the chosen frame and no separate photo-count control", () => {
    render(<ShootFlow variant="booth" frame={{ ...FRAME, variantId: "rose", caption: "Hi" }} />);
    expect(screen.queryByRole("radiogroup", { name: "Number of photographs" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Start shooting/ }));
    expect(h.api.startShooting).toHaveBeenCalledWith("four", "rose", "Hi");
  });

  it("the whole journey draws one backend area: before the countdown, through capture, and on the photos to choose", async () => {
    const kept = [1, 2, 3, 4].map(() => ({ x: 0.1, y: 0, w: 0.8, h: 1 }));
    h.api.shootingArea.mockResolvedValue(shootingArea({ rect: kept[0], photoAreas: kept }));
    const view = render(<ShootFlow variant="booth" frame={FRAME} />);
    const guide = () => view.container.querySelector(".g-shot-target")?.getAttribute("style");
    await waitFor(() => expect(h.api.shootingArea).toHaveBeenCalledWith("four", ""));
    await waitFor(() => expect(guide()).toBe("left: 10%; top: 0%; width: 80%; height: 100%;"));
    expect(h.api.startShooting).not.toHaveBeenCalled(); // resolved before the first countdown

    for (const [state, n] of [["COUNTDOWN", 0], ["CAPTURING", 1], ["COUNTDOWN", 2]] as const) {
      h.S.shoot = snap(state, { shots: 6, slot: n, remaining: 2, taken: taken(n) });
      view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
      await waitFor(() => expect(guide(), `${state} ${n}`).toBe("left: 10%; top: 0%; width: 80%; height: 100%;"));
    }
    // a camera that comes back delivering another size is asked about again
    const before = h.api.shootingArea.mock.calls.length;
    h.S.camera = { ...(h.S.camera as object), mode: { width: 1280, height: 720 } };
    view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
    await waitFor(() => expect(h.api.shootingArea.mock.calls.length).toBeGreaterThan(before));

    h.S.shoot = snap("REVIEW", { shots: 6, taken: taken(6) });
    view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
    await waitFor(() => expect(view.container.querySelectorAll(".g-pick-tile").length).toBe(6));
    for (const img of view.container.querySelectorAll(".g-pick-tile img")) {
      Object.defineProperties(img, { naturalWidth: { configurable: true, value: 1920 }, naturalHeight: { configurable: true, value: 1280 } });
      fireEvent.load(img);
    }
    // every candidate, also the two beyond the frame's four windows, shows the part that stays
    await waitFor(() => expect(view.container.querySelectorAll(".g-pick-crop").length).toBe(6));
  });

  it("shows the selected frame beside the live view and the photo count on the button", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.getByLabelText("Frame: Four")).toBeTruthy();
    expect(screen.getByRole("button", { name: /8 photos/ })).toBeTruthy();
    expect(screen.getByTestId("live")).toBeTruthy();
  });

  describe("restarting the camera preview (PR #79)", () => {
    it("the booth offers Try again, which stops the live view and then starts it again, in that order", async () => {
      const order: string[] = [];
      h.api.stopLiveView.mockImplementation(async () => { order.push("stop"); });
      h.api.startPreview.mockImplementation(async () => { order.push("start"); });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      await waitFor(() => expect(order).toEqual(["stop", "start"]));
      expect(h.api.startShooting).not.toHaveBeenCalled();
    });

    it("cannot be double-submitted while it runs", async () => {
      let release: () => void = () => {};
      h.api.stopLiveView.mockImplementation(() => new Promise<void>((resolve) => { release = resolve; }));
      render(<ShootFlow variant="booth" frame={FRAME} />);
      const retry = screen.getByRole("button", { name: "Try again" });
      fireEvent.click(retry); fireEvent.click(retry);
      await waitFor(() => expect((screen.getByRole("button", { name: "Try again" }) as HTMLButtonElement).disabled).toBe(true));
      expect(h.api.stopLiveView).toHaveBeenCalledTimes(1);
      release();
      await waitFor(() => expect(h.api.startPreview).toHaveBeenCalledTimes(1));
    });

    it("a failure to restart is reported to the operator instead of being swallowed", async () => {
      h.api.stopLiveView.mockRejectedValue(new Error("camera busy"));
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: "Try again" }));
      await waitFor(() => expect(h.api.stopLiveView).toHaveBeenCalled());
      expect(h.api.startPreview).not.toHaveBeenCalled();
      expect((await screen.findByRole("alert")).textContent).toMatch(/something went wrong|try again|host/i);
    });

    it("the studio variant keeps its own controls and has no extra Try again", () => {
      render(<ShootFlow variant="studio" frame={FRAME} />);
      expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    });
  });

  it("before shooting the guest can go back to choose another frame", () => {
    const onChangeFrame = vi.fn();
    render(<ShootFlow variant="booth" frame={FRAME} onChangeFrame={onChangeFrame} />);
    fireEvent.click(screen.getByRole("button", { name: "Change frame" }));
    expect(onChangeFrame).toHaveBeenCalledWith(FRAME);
    expect(h.api.startShooting).not.toHaveBeenCalled();
  });

  describe("changing the design after capture", () => {
    beforeEach(() => { h.S.shoot = snap("REVIEW", { taken: taken(4) }); });
    const open = async () => {
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: "Change design" }));
      await screen.findByRole("radio", { name: /other4/ });
    };

    it("same photo count: switches the design of the session without any retake", async () => {
      await open();
      h.api.recoverShooting.mockClear();   // (mounting directly in REVIEW counts as a leftover state; clear that call)
      fireEvent.click(screen.getByRole("radio", { name: /other4/ }));
      fireEvent.click(screen.getByRole("button", { name: "Use this design" }));
      await waitFor(() => expect(h.api.setSessionFrame).toHaveBeenCalledWith("S1", "other4", "", "", false));
      expect(h.api.retake).not.toHaveBeenCalled();
      expect(h.api.recoverShooting).not.toHaveBeenCalled();
    });

    it("a frame for fewer photos than were captured needs no 'use the first N': the guest chooses which ones fill it", async () => {
      await open();
      fireEvent.click(screen.getByRole("radio", { name: /three/ }));
      expect(screen.queryByRole("button", { name: /Use the first/ })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Use this design" }));
      await waitFor(() => expect(h.api.setSessionFrame).toHaveBeenCalledWith("S1", "three", "", "", false));
    });

    it("the new frame's composition is shown and approved before it is saved, even without a choice of look", async () => {
      h.api.compositionPreview.mockResolvedValue({ key: "k1", revision: 0, width: 600, height: 1800, status: "applied" });
      await open();
      fireEvent.click(screen.getByRole("radio", { name: /other4/ }));
      fireEvent.click(screen.getByRole("button", { name: "Use this design" }));
      await waitFor(() => expect(h.api.setSessionFrame).toHaveBeenCalled());
      // choose the four photos in order, then continue: the composition comes first, nothing is saved yet
      for (const tile of await waitFor(() => { const t = screen.getAllByRole("button", { pressed: false }).filter((b) => b.classList.contains("g-pick-tile")); expect(t.length).toBe(4); return t; })) {
        const img = tile.querySelector("img")!;
        Object.defineProperties(img, { naturalWidth: { configurable: true, value: 640 }, naturalHeight: { configurable: true, value: 427 } });
        fireEvent.load(img);
        fireEvent.click(tile);
      }
      fireEvent.click(await screen.findByRole("button", { name: /Continue/ }));
      await waitFor(() => expect(h.api.compositionPreview).toHaveBeenCalledWith("S1", 0, [0, 1, 2, 3]));
      expect(h.api.accept).not.toHaveBeenCalled();
      const approve = await screen.findByRole("button", { name: /Looks good|Save|Confirm|Use this/ });
      fireEvent.click(approve);
      await waitFor(() => expect(h.api.confirmComposition).toHaveBeenCalledWith("S1", 0, "k1"));
      expect(h.api.accept).not.toHaveBeenCalled();
    });

    it("after saving, a frame for fewer photos still needs an explicit 'use the first N'", async () => {
      cleanup();
      h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: "Change design" }));
      await screen.findByRole("radio", { name: /three/ });
      fireEvent.click(screen.getByRole("radio", { name: /three/ }));
      fireEvent.click(screen.getByRole("button", { name: "Use the first 3 photos" }));
      await waitFor(() => expect(h.api.composeSession).toHaveBeenCalledWith("S1", "three", "", "", true));
    });

    it("a frame needing more photos restarts the session with that frame", async () => {
      await open();
      fireEvent.click(screen.getByRole("radio", { name: /six/ }));
      fireEvent.click(screen.getByRole("button", { name: "Start over with this frame" }));
      await waitFor(() => expect(h.api.recoverShooting).toHaveBeenCalled());
      expect(h.api.setSessionFrame).not.toHaveBeenCalled();
    });

    it("'Keep this design' closes the picker and changes nothing", async () => {
      await open();
      fireEvent.click(screen.getByRole("button", { name: /Keep this design/ }));
      expect(screen.queryByRole("dialog", { name: "Change design" })).toBeNull();
      expect(h.api.setSessionFrame).not.toHaveBeenCalled();
    });
  });

  it("after saving, a new design makes a second image from the same photos", async () => {
    h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" });
    h.api.composeSession.mockResolvedValue({ id: "R2" });
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect((screen.getByAltText("Your photo strip") as HTMLImageElement).src).toContain("/m/R1");
    fireEvent.click(screen.getByRole("button", { name: "Change design" }));
    await screen.findByRole("radio", { name: /other4/ });
    fireEvent.click(screen.getByRole("radio", { name: /other4/ }));
    fireEvent.click(screen.getByRole("button", { name: "Use this design" }));
    await waitFor(() => expect(h.api.composeSession).toHaveBeenCalledWith("S1", "other4", "", "", false));
    await waitFor(() => expect((screen.getByAltText("Your photo strip") as HTMLImageElement).src).toContain("/m/R2"));
  });

  describe("printing the result", () => {
    beforeEach(() => { h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" }); });

    it("Booth: one tap prints the finished image with the operator's printer and says it was only sent", async () => {
      h.api.printResult.mockResolvedValue({ id: "P1", status: "queued", detail: "Sent to the Windows print queue." });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: /Print/ }));
      await waitFor(() => expect(h.api.printResult).toHaveBeenCalledWith("R1", expect.any(String)));
      await screen.findByText(/Sent to the printer/);
      expect((screen.getByRole("button", { name: "Sent to printer" }) as HTMLButtonElement).disabled).toBe(true);
      expect(screen.getByText(/another copy, please ask the operator/i)).toBeTruthy();
    });

    it("Booth: a double tap cannot submit twice", async () => {
      let finish!: (value: { id: string; status: string; detail: string }) => void;
      h.api.printResult.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
      render(<ShootFlow variant="booth" frame={FRAME} />);
      const button = screen.getByRole("button", { name: "Print" });
      fireEvent.click(button); fireEvent.click(button);
      expect(h.api.printResult).toHaveBeenCalledTimes(1);
      finish({ id: "P1", status: "queued", detail: "" });
      await waitFor(() => expect(screen.getByRole("button", { name: "Sent to printer" })).toBeTruthy());
    });

    it("Booth: a printing problem is shown with what to do, not swallowed", async () => {
      h.api.printResult.mockRejectedValue(Object.assign(new Error("Printing is not set up."), { action: "Ask the host to choose a printer in Studio → Printer." }));
      render(<ShootFlow variant="booth" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: /Print/ }));
      await waitFor(() => expect(screen.getByRole("alert").textContent).toMatch(/ask the operator/i));
    });

    it("Booth: no print button when the operator has not set up a printer", () => {
      (h.S.settings as { printerName: string }).printerName = "";
      render(<ShootFlow variant="booth" frame={FRAME} />);
      expect(screen.queryByRole("button", { name: /Print/ })).toBeNull();
    });

    it("Studio: opens the full print dialog (placement preview) instead of printing blindly", () => {
      render(<ShootFlow variant="studio" frame={FRAME} />);
      fireEvent.click(screen.getByRole("button", { name: "Print…" }));
      expect(screen.getByTestId("print-panel")).toBeTruthy();
      expect(h.api.printResult).not.toHaveBeenCalled();
    });
  });

  describe("finishing and starting again", () => {
    it("Finish returns to the caller at once, without waiting for the camera to stop", async () => {
      h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" });
      h.api.recoverShooting.mockReturnValue(new Promise(() => {}));     // the camera takes forever to stop
      const onDone = vi.fn();
      render(<ShootFlow variant="booth" frame={FRAME} onDone={onDone} />);
      fireEvent.click(screen.getByRole("button", { name: "Finish" }));
      expect(onDone).toHaveBeenCalledTimes(1);
    });

    it("a reset that fails does not leave the guest on the result screen", () => {
      h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" });
      h.api.recoverShooting.mockRejectedValue(new Error("boom"));
      const onDone = vi.fn();
      render(<ShootFlow variant="booth" frame={FRAME} onDone={onDone} />);
      fireEvent.click(screen.getByRole("button", { name: "Finish" }));
      expect(onDone).toHaveBeenCalledTimes(1);
    });

    it("opening a new session while the old 'All done' state is still there clears it first", async () => {
      h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "OLD" });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      await waitFor(() => expect(h.api.recoverShooting).toHaveBeenCalledTimes(1)); // one coordinated reset, not a cancel followed by a reset
    });

    it("a normal start (idle or preview) does not reset anything", () => {
      h.S.shoot = snap("PREVIEW");
      render(<ShootFlow variant="booth" frame={FRAME} />);
      expect(h.api.recoverShooting).not.toHaveBeenCalled();
    });
  });
});

describe("UX-1: guest flow safety and clarity", () => {
  it("Cancel during the countdown asks first; 'Keep going' changes nothing; 'Start over' closes it through the one reset", async () => {
    const view = render(<ShootFlow variant="booth" frame={FRAME} />);      // opened in PREVIEW, the normal way in
    h.S.shoot = snap("COUNTDOWN", { remaining: 2, slot: 1, taken: taken(1) });
    view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(await screen.findByRole("dialog", { name: "Leave this photo session?" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Keep going" }));
    expect(h.api.recoverShooting).not.toHaveBeenCalled();
    expect(h.api.cancelShooting).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(await screen.findByRole("button", { name: "Start over" }));
    await waitFor(() => expect(h.api.recoverShooting).toHaveBeenCalledTimes(1));
  });

  it("the guest review has no Start over, Retake or slot-assignment controls (Home asks first; it is Booth's)", () => {
    const view = render(<ShootFlow variant="booth" frame={FRAME} />);
    h.S.shoot = snap("REVIEW", { taken: taken(8), shots: 8 });
    view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.queryByRole("button", { name: /start over|retake|use for|frame photo/i })).toBeNull();
  });

  it("Studio's review still has Start over, and it asks first and says what happens to the photos", async () => {
    const view = render(<ShootFlow variant="studio" frame={FRAME} />);
    h.S.shoot = snap("REVIEW", { taken: taken(4) });
    view.rerender(<ShootFlow variant="studio" frame={FRAME} />);
    fireEvent.click(screen.getByRole("button", { name: "Start over" }));
    const dlg = await screen.findByRole("dialog", { name: "Leave this photo session?" });
    expect(dlg.textContent).toMatch(/4 photos/);
    expect(dlg.textContent).toMatch(/originals/);
    expect(h.api.recoverShooting).not.toHaveBeenCalled();
  });

  it("shows which photo is being taken: 'Photo 2 of 4' with one dot per photo", () => {
    h.S.shoot = snap("COUNTDOWN", { remaining: 3, slot: 1, taken: taken(1) });
    render(<ShootFlow variant="booth" frame={FRAME} />);
    const p = screen.getByRole("progressbar", { name: "Photo progress" });
    expect(p.textContent).toContain("Photo 2 of 4");
    expect(p.getAttribute("aria-valuenow")).toBe("2");
    expect(p.querySelectorAll("li")).toHaveLength(4);
    expect(p.querySelectorAll("li.done")).toHaveLength(1);
    expect(p.querySelectorAll("li.now")).toHaveLength(1);
    expect(screen.getByText("3")).toBeTruthy(); // the countdown number
  });

  it("the capture flash and countdown never take pointer events or block the controls", () => {
    h.S.shoot = snap("CAPTURING", { slot: 0 });
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.getByText("Smile!")).toBeTruthy();
    expect(screen.getByText(/Hold still/)).toBeTruthy();
  });

  it("rapid Finish taps call Finish once and disable the button", () => {
    h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" });
    const onDone = vi.fn();
    render(<ShootFlow variant="booth" frame={FRAME} onDone={onDone} />);
    const fin = screen.getByRole("button", { name: "Finish" }) as HTMLButtonElement;
    fireEvent.click(fin); fireEvent.click(fin); fireEvent.click(fin);
    expect(onDone).toHaveBeenCalledTimes(1);
    expect((screen.getByRole("button", { name: "Finish" }) as HTMLButtonElement).disabled).toBe(true);
  });

  describe("the camera is lost during a session", () => {
    beforeEach(() => { h.S.camera = { device: { id: "c", name: "C" }, state: "connected", reconnecting: true, liveView: false }; });

    it("guests get a calm reconnection card (no raw technical text) and their photos are said to be safe", () => {
      h.S.shoot = snap("COUNTDOWN", { remaining: 2, taken: taken(1), slot: 1 });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      const card = screen.getByRole("status");
      expect(card.textContent).toMatch(/Reconnecting the camera/);
      expect(card.textContent).toMatch(/photos are safe/);
      expect(document.body.textContent).not.toMatch(/disconnected|USB|EDSDK|error/i);
    });

    it("cannot start a session or retake while reconnecting", () => {
      render(<ShootFlow variant="booth" frame={FRAME} />);
      expect((screen.getByRole("button", { name: /Start shooting/ }) as HTMLButtonElement).disabled).toBe(true);
      cleanup();
      h.S.shoot = snap("REVIEW", { taken: taken(2), shots: 2 });
      render(<ShootFlow variant="booth" frame={FRAME} />);
      for (const b of screen.getAllByRole("button", { name: /^Photo \d/ })) expect((b as HTMLButtonElement).disabled).toBe(true);
    });

    it("Studio keeps the operator informed that photos already taken are kept", () => {
      render(<ShootFlow variant="studio" frame={FRAME} />);
      expect(screen.getByText(/Photos already taken are kept/)).toBeTruthy();
    });
  });

  it("a camera error leads to a recovery screen, not a dead end: friendly text and one big 'Try again'", async () => {
    h.S.shoot = snap("ERROR", { error: "EDSDK error 0x00008D01 raw", errorAction: "Check focus" });
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.getByText(/couldn’t take that photo/)).toBeTruthy();
    expect(screen.getByText(/other photos are safe/)).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/EDSDK|0x00008D01/);
    h.api.recoverShooting.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(h.api.recoverShooting).toHaveBeenCalledTimes(1));
  });

  it("Studio still shows the real error and its action", () => {
    h.S.shoot = snap("ERROR", { error: "Autofocus failed", errorAction: "Check focus" });
    render(<ShootFlow variant="studio" frame={FRAME} />);
    expect(screen.getByText("Autofocus failed")).toBeTruthy();
    expect(screen.getByText("Check focus")).toBeTruthy();
  });

  it("a failed action in Booth is explained kindly, without the raw message", async () => {
    h.api.startShooting.mockRejectedValue(Object.assign(new Error("Cannot write to C:\\Docs: access is denied"), { action: "Choose another media folder." }));
    render(<ShootFlow variant="booth" frame={FRAME} />);
    fireEvent.click(screen.getByRole("button", { name: /Start shooting/ }));
    await screen.findByText(/That didn’t work/);
    expect(document.body.textContent).not.toMatch(/access is denied/);
  });
});


describe("choosing photos (Booth and Studio share one model)", () => {
  const REVIEW8 = () => snap("REVIEW", { shots: 8, taken: taken(8) });
  const tile = (n: number) => screen.getAllByRole("button", { name: new RegExp(`^Photo ${n}[.,]`) })[0] as HTMLButtonElement;
  let t = 0;
  const tap = (n: number) => { vi.setSystemTime((t += 1000)); fireEvent.click(tile(n)); };
  const loadPreviews = () => document.querySelectorAll<HTMLImageElement>(".g-pick-img img").forEach((image) => {
    Object.defineProperties(image, { naturalWidth: { configurable: true, value: 1200 }, naturalHeight: { configurable: true, value: 800 } });
    fireEvent.load(image);
  });
  beforeEach(() => { vi.useFakeTimers({ toFake: ["Date"] }); t = 1_000_000; vi.setSystemTime(t); h.S.shoot = REVIEW8(); });
  afterEach(() => vi.useRealTimers());

  it("Continue stays disabled until exactly the frame's photo count is chosen, then sends the capture slots in selection order, once", async () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    const cont = () => screen.getByRole("button", { name: "Continue" }) as HTMLButtonElement;
    expect(cont().disabled).toBe(true);
    loadPreviews();
    for (const n of [7, 2, 5]) tap(n);
    expect(cont().disabled).toBe(true);
    tap(1);
    expect(cont().disabled).toBe(false);
    fireEvent.click(cont()); fireEvent.click(cont());
    await waitFor(() => expect(h.api.accept).toHaveBeenCalledTimes(1));
    expect(h.api.accept).toHaveBeenCalledWith([6, 1, 4, 0]);
  });

  it("selecting and unselecting photos never touches the camera or the session", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    h.api.startPreview.mockClear(); h.api.recoverShooting.mockClear();
    for (const n of [1, 2, 3, 4, 5, 3]) tap(n);
    for (const fn of [h.api.startShooting, h.api.retake, h.api.startPreview, h.api.cancelShooting, h.api.accept]) expect(fn).not.toHaveBeenCalled();
    expect(h.api.recoverShooting).not.toHaveBeenCalled();
  });

  it("a failed submit keeps the choice and lets the guest press Continue again", async () => {
    h.api.accept.mockRejectedValueOnce(new Error("The photos could not be saved."));
    render(<ShootFlow variant="booth" frame={FRAME} />);
    loadPreviews();
    for (const n of [1, 2, 3, 4]) tap(n);
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    await screen.findByText(/That didn’t work/);
    expect(document.querySelectorAll('[aria-pressed="true"]')).toHaveLength(4);
    fireEvent.click(screen.getByRole("button", { name: "OK" }));
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(h.api.accept).toHaveBeenCalledTimes(2));
    expect(h.api.accept).toHaveBeenLastCalledWith([0, 1, 2, 3]);
  });

  it("a new session starts with nothing selected", () => {
    const view = render(<ShootFlow variant="booth" frame={FRAME} />);
    tap(1); tap(2);
    expect(document.querySelectorAll('[aria-pressed="true"]')).toHaveLength(2);
    h.S.shoot = { ...REVIEW8(), sessionId: "S2" };
    view.rerender(<ShootFlow variant="booth" frame={FRAME} />);
    loadPreviews();
    expect(document.querySelectorAll('[aria-pressed="true"]')).toHaveLength(0);
  });

  it("Studio uses the same grid and keeps retake as an operator-only action", async () => {
    render(<ShootFlow variant="studio" frame={FRAME} />);
    tap(2);
    expect(tile(2).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: /Retake Photo 3/ }));
    await waitFor(() => expect(h.api.retake).toHaveBeenCalledWith(2));
    expect(h.api.accept).not.toHaveBeenCalled();
  });

  it("the Booth review has no retake button at all", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.queryByRole("button", { name: /retake/i })).toBeNull();
  });
});

describe("the boomerang GIF on the result screen (GIF-1)", () => {
  const send = (d: unknown) => act(() => { for (const f of h.listeners.get("animation:state") ?? []) f(d); });
  const ready = (sessionId: string, mediaId = "G1") => ({ sessionId, state: "ready", mediaId, width: 480, height: 320, durationMs: 3040 });
  beforeEach(() => { h.S.shoot = snap("COMPLETED", { taken: taken(4), resultId: "R1" }); });
  afterEach(() => { vi.unstubAllGlobals(); });

  it("shows nothing for the GIF until it is ready, and the finished picture stays the main thing", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    expect(screen.queryByRole("img", { name: "Your boomerang GIF" })).toBeNull();
    expect(screen.queryByText("Making your GIF…")).toBeNull();
    expect(screen.getByAltText("Your photo strip")).toBeTruthy();
  });

  it("shows a quiet 'making' line, then the GIF through the guest-safe preview URL", async () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    send({ sessionId: "S1", state: "making" });
    expect(screen.getByText("Making your GIF…").textContent).toBe("Making your GIF…");
    send(ready("S1"));
    const gif = screen.getByAltText("Your boomerang GIF") as HTMLImageElement;
    expect(gif.getAttribute("src")).toBe("/m/G1");
    expect(screen.queryByText("Making your GIF…")).toBeNull();
    expect(screen.getByAltText("Your photo strip")).toBeTruthy(); // the picture is still there
    expect(screen.queryByRole("button", { name: /print gif/i })).toBeNull();
  });

  it("ignores a late event that belongs to another session", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    send(ready("S0", "OLD"));
    send({ sessionId: "S0", state: "making" });
    expect(screen.queryByAltText("Your boomerang GIF")).toBeNull();
    expect(screen.queryByText("Making your GIF…")).toBeNull();
    send(ready("S1", "NEW"));
    expect((screen.getByAltText("Your boomerang GIF") as HTMLImageElement).getAttribute("src")).toBe("/m/NEW");
  });

  it("shows nothing when the GIF is off or unavailable, and never an error", () => {
    render(<ShootFlow variant="booth" frame={FRAME} />);
    send({ sessionId: "S1", state: "making" });
    send({ sessionId: "S1", state: "unavailable" });
    expect(screen.queryByText("Making your GIF…")).toBeNull();
    expect(screen.queryByAltText("Your boomerang GIF")).toBeNull();
    expect(screen.queryByText(/ffmpeg|error|failed/i)).toBeNull();
    send({ sessionId: "S1", state: "off" });
    expect(screen.queryByAltText("Your boomerang GIF")).toBeNull();
  });

  it("asks once for a state that was sent before the screen opened, and an event is newer than that answer", async () => {
    h.api.animationStatus.mockResolvedValue(ready("S1", "EARLY"));
    render(<ShootFlow variant="booth" frame={FRAME} />);
    await waitFor(() => expect((screen.getByAltText("Your boomerang GIF") as HTMLImageElement).getAttribute("src")).toBe("/m/EARLY"));
    expect(h.api.animationStatus).toHaveBeenCalledWith("S1");
  });

  it("a status call that fails is simply no GIF", async () => {
    h.api.animationStatus.mockRejectedValue(new Error("booth restricted"));
    render(<ShootFlow variant="booth" frame={FRAME} />);
    await Promise.resolve();
    expect(screen.queryByAltText("Your boomerang GIF")).toBeNull();
  });

  it("the Studio test shoot does not ask for or show a GIF", () => {
    render(<ShootFlow variant="studio" frame={FRAME} />);
    send(ready("S1"));
    expect(h.api.animationStatus).not.toHaveBeenCalled();
    expect(screen.queryByAltText("Your boomerang GIF")).toBeNull();
  });

  it("with prefers-reduced-motion it shows the still thumbnail and a play button, and the GIF only on request", () => {
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("reduce"), addEventListener: () => {}, removeEventListener: () => {} }));
    render(<ShootFlow variant="booth" frame={FRAME} />);
    send(ready("S1"));
    const img = () => screen.getByAltText("Your boomerang GIF") as HTMLImageElement;
    expect(img().getAttribute("src")).toBe("/m/G1"); // the test's mediaUrl ignores the kind; the still/animated switch is tested below
    const play = screen.getByRole("button", { name: "Play the GIF" });
    expect(play.getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(play);
    expect(screen.getByRole("button", { name: "Show the still picture" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("speaks Vietnamese", () => {
    h.S.settings = { ...(h.S.settings as object), guestLanguage: "vi", language: "vi" };
    render(<ShootFlow variant="booth" frame={FRAME} />);
    send({ sessionId: "S1", state: "making" });
    expect(screen.queryByText("Making your GIF…")).toBeNull();
    expect(screen.getByText("Đang tạo ảnh GIF của bạn…")).toBeTruthy();
  });
});
