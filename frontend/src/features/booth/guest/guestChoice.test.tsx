import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FrameChoice, GuestLook, GuestSessionLook, ShootSnapshot } from "../../../shared/types";

// The guest's choice of look, from the cards to the approved picture, against a mocked backend.
const h = vi.hoisted(() => ({
  api: {
    startPreview: vi.fn(), startShooting: vi.fn(), startGuestShooting: vi.fn(), recoverShooting: vi.fn(), resetShooting: vi.fn(), accept: vi.fn(), listFrames: vi.fn(), prepareMode: vi.fn(), setLiveLook: vi.fn(async () => {}),
    guestOptions: vi.fn(), sessionEnhancement: vi.fn(), setSessionLook: vi.fn(), compositionPreview: vi.fn(), confirmComposition: vi.fn(), getMedia: vi.fn(), enhancementPresets: vi.fn(),
  },
  S: {} as Record<string, unknown>,
}));
vi.mock("../../../app/state", () => ({ useApp: () => h.S }));
vi.mock("../../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => Object.assign(new Error(e instanceof Error ? e.message : String(e)), { action: "" }) }));
vi.mock("../../../shared/fullscreen", () => ({ enterFullscreen: () => Promise.resolve(), leaveFullscreen: () => Promise.resolve() }));
vi.mock("../../../shared/ui", async (orig) => ({ ...(await orig<typeof import("../../../shared/ui")>()), LivePreview: () => <div data-testid="live" />, SimulatedRibbon: () => null }));

import { Booth, IDLE_FRAMES_MS } from "../Booth";
import { ShootFlow } from "../ShootFlow";
import { sessionGate } from "../sessionGate";

const FRAME: FrameChoice = { id: "three", name: "Three", variantId: "", caption: "", photos: 3, format: "2×6 strip" };
const look = (id: string, o: Partial<GuestLook> = {}): GuestLook => ({ id, name: "", presetId: id === "original" ? "original" : "seoul-soft", beauty: "off", limited: false, styleNameKey: undefined, styleName: "Soft", ...o });
const LOOKS = [look("original"), look("warm", { name: "Warm" }), look("glow", { name: "Glow", beauty: "natural" })];
const options = (mode = "guest_selection", looks = LOOKS) => ({ mode, looks, defaultLookId: "warm", sample: "illustration" });
const session = (o: Partial<GuestSessionLook> = {}): GuestSessionLook =>
  ({ sessionId: "S1", mode: "guest_flexible", lookId: "warm", revision: 1, looks: LOOKS, canChange: true, processed: true, thumbnails: true, requirePreviews: false, sample: "illustration", ...o });
const preview = (o: object = {}) => ({ key: "k1", revision: 1, lookId: "warm", width: 600, height: 1800, status: "applied", ...o });
const snap = (state: ShootSnapshot["state"], o: Partial<ShootSnapshot> = {}): ShootSnapshot => ({ state, version: 1, sessionId: "S1", shots: 4, slot: 0, remaining: 0, taken: [], simulated: false, ...o });
const taken = (ids = ["m0", "m1", "m2", "m3"]) => ids.map((mediaId, slot) => ({ slot, mediaId, simulated: false }));

beforeEach(() => {
  sessionGate._forget();
  for (const k of Object.keys(h.api)) (h.api as Record<string, ReturnType<typeof vi.fn>>)[k].mockReset().mockResolvedValue(undefined);
  h.S = {
    shoot: snap("PREVIEW"), camera: { device: { id: "c", name: "C", driver: "uvc" }, state: "connected", reconnecting: false, liveView: true },
    settings: { templateId: "", printerName: "", shots: 4, language: "en" }, readiness: { status: "ready", canStart: true, items: [] }, video: { state: "idle" },
    boot: { mediaBase: "http://127.0.0.1:9", mediaToken: "tok" }, mediaUrl: (id: string, kind: string) => `/m/${id}/${kind}`, frameUrl: (id: string) => `/f/${id}`, toast: vi.fn(),
  };
  const frame = { id: "three", name: "Three", category: "Classic", photos: 3, format: "2×6 strip", enabled: true, pixelW: 600, pixelH: 1800, variants: [], widthIn: 2, heightIn: 6, dpi: 300, slots: [], background: "#fff", kind: "strip", order: 1, revision: 1 };
  h.api.listFrames.mockResolvedValue({ frames: [frame], categories: ["Classic"], errors: [], dir: "", default: "three" });
  h.api.prepareMode.mockResolvedValue({ mode: "photo", ready: true, switched: false, needsFallback: false, preferred: {}, message: "" });
  h.api.enhancementPresets.mockResolvedValue([]);
  h.api.sessionEnhancement.mockResolvedValue(session());
  h.api.compositionPreview.mockResolvedValue(preview());
  window.location.hash = "";
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

async function toFrames() {
  fireEvent.click(screen.getByRole("button", { name: /Take photos/ }));
  await waitFor(() => expect((screen.getByRole("button", { name: "Continue" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("button", { name: "Continue" }));
}
const cards = () => screen.getAllByRole("radio").filter((r) => r.hasAttribute("data-look"));

describe("choosing a vibe", () => {
  it("is skipped when the operator has not enabled it, and the session starts as before", async () => {
    h.api.guestOptions.mockResolvedValue({ mode: "operator_locked", looks: [], defaultLookId: "", sample: "illustration" });
    render(<Booth onExited={() => {}} />);
    await toFrames();
    await screen.findByTestId("live");
    expect(document.querySelector(".g-vibes")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Start shooting/ }));
    await waitFor(() => expect(h.api.startShooting).toHaveBeenCalledWith("three", "", ""));
    expect(h.api.startGuestShooting).not.toHaveBeenCalled();
  });

  it("is skipped when the options cannot be read, rather than trapping the guest", async () => {
    h.api.guestOptions.mockRejectedValue(new Error("backend"));
    render(<Booth onExited={() => {}} />);
    await toFrames();
    await screen.findByTestId("live");
  });

  it("shows only the approved looks, each with a real rendered sample and the default preselected", async () => {
    h.api.guestOptions.mockResolvedValue(options());
    render(<Booth onExited={() => {}} />);
    await toFrames();
    await waitFor(() => expect(cards()).toHaveLength(3));
    expect(cards().map((c) => c.getAttribute("data-look"))).toEqual(["original", "warm", "glow"]);
    expect(cards()[1].getAttribute("aria-checked")).toBe("true");
    const src = cards()[2].querySelector("img")!.getAttribute("src")!;
    expect(src).toContain("/guest/card?look=glow");
    expect(src).not.toMatch(/latest|src=/);
    expect(document.querySelector("input[type=range]")).toBeNull();
    expect(h.api.prepareMode).not.toHaveBeenCalled(); // the camera is not started while choosing
  });

  it("starts the session with the look the guest tapped; the next guest gets the default again", async () => {
    h.api.guestOptions.mockResolvedValue(options());
    render(<Booth onExited={() => {}} />);
    await toFrames();
    await waitFor(() => expect(cards()).toHaveLength(3));
    fireEvent.click(cards()[2]);
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    // the live preview shows the pick before any photo is taken
    await waitFor(() => expect(h.api.setLiveLook).toHaveBeenCalledWith("glow"));
    fireEvent.click(await screen.findByRole("button", { name: /Start shooting/ }));
    await waitFor(() => expect(h.api.startGuestShooting).toHaveBeenCalledWith("three", "", "", "glow"));
    expect(h.api.startShooting).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Home" }));
    await screen.findByRole("button", { name: /Take photos/ });
    expect(h.api.setLiveLook).toHaveBeenLastCalledWith("");
    await toFrames();
    await waitFor(() => expect(cards()).toHaveLength(3));
    expect(cards()[1].getAttribute("aria-checked")).toBe("true");
  });

  it("returns to Welcome when left idle", async () => {
    h.api.guestOptions.mockResolvedValue(options());
    render(<Booth onExited={() => {}} />);
    await toFrames();
    await waitFor(() => expect(cards()).toHaveLength(3));
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    fireEvent.pointerDown(document.querySelector(".booth-root")!);
    act(() => { vi.advanceTimersByTime(IDLE_FRAMES_MS + 100); });
    expect(screen.getByRole("button", { name: /Take photos/ })).toBeTruthy();
  });

  it("is offered in Vietnamese", async () => {
    h.api.guestOptions.mockResolvedValue(options());
    (h.S.settings as { guestLanguage: string }).guestLanguage = "vi";
    render(<Booth onExited={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: /Chụp ảnh/ }));
    await waitFor(() => expect((screen.getByRole("button", { name: "Tiếp tục" }) as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Tiếp tục" }));
    expect(await screen.findByRole("heading", { name: "Chọn phong cách ảnh" })).toBeTruthy();
    expect(within(cards()[0]).getByText("Nguyên bản")).toBeTruthy();
  });
});

describe("choosing photos and approving the picture", () => {
  beforeEach(() => { h.S.shoot = snap("REVIEW", { taken: taken() }); });
  const flow = () => render(<ShootFlow variant="booth" frame={FRAME} lookId="warm" />);
  const tile = (slot: number) => document.querySelector(`[data-slot="${slot}"]`) as HTMLButtonElement;
  const loadAll = () => document.querySelectorAll<HTMLImageElement>(".g-pick-img img").forEach((img) => {
    Object.defineProperty(img, "naturalWidth", { value: 480, configurable: true }); Object.defineProperty(img, "naturalHeight", { value: 320, configurable: true });
    fireEvent.load(img);
  });
  const choose = async (order = [2, 0, 3]) => {
    await waitFor(() => expect(tile(0).querySelector("img")!.getAttribute("src")).toContain("/guest/photo"));
    loadAll();
    for (const s of order) fireEvent.click(tile(s));
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
  };

  it("shows the candidates with the look, then the real composition before anything is saved", async () => {
    flow();
    await waitFor(() => expect(tile(1).querySelector("img")!.getAttribute("src")).toMatch(/guest\/photo\?session=S1&media=m1&rev=1/));
    await choose();
    await waitFor(() => expect(h.api.compositionPreview).toHaveBeenCalledWith("S1", 1, [2, 0, 3]));
    const img = await screen.findByAltText("Preview of your finished picture");
    expect(img.getAttribute("src")).toContain("/guest/composition?session=S1&key=k1");
    expect(h.api.accept).not.toHaveBeenCalled();
    expect(h.api.confirmComposition).not.toHaveBeenCalled();
    const ok = screen.getByRole("button", { name: "Looks good" });
    fireEvent.click(ok); fireEvent.click(ok);
    await waitFor(() => expect(h.api.confirmComposition).toHaveBeenCalledWith("S1", 1, "k1"));
    expect(h.api.confirmComposition).toHaveBeenCalledTimes(1);
  });

  it("changes the vibe on the final preview without losing the chosen photos or their order", async () => {
    h.api.setSessionLook.mockResolvedValue(session({ lookId: "glow", revision: 2 }));
    flow();
    await choose();
    await screen.findByAltText("Preview of your finished picture");
    h.api.compositionPreview.mockResolvedValue(preview({ key: "k2", revision: 2, lookId: "glow" }));
    fireEvent.click(screen.getByRole("button", { name: "Change vibe" }));
    const dialog = screen.getByRole("dialog", { name: "Change vibe" });
    expect(within(dialog).getAllByRole("radio")[0].querySelector("img")!.getAttribute("src")).toContain("session=S1");
    fireEvent.click(within(dialog).getByRole("radio", { name: /Glow/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Use this vibe" }));
    await waitFor(() => expect(h.api.setSessionLook).toHaveBeenCalledWith("S1", "glow", 1));
    await waitFor(() => expect(h.api.compositionPreview).toHaveBeenLastCalledWith("S1", 2, [2, 0, 3]));
    expect(h.api.startGuestShooting).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Choose photos" }));
    expect(tile(2).getAttribute("aria-pressed")).toBe("true");
    expect(tile(2).textContent).toContain("1");
    expect(tile(0).textContent).toContain("2");
    expect(tile(3).textContent).toContain("3");
    expect(tile(1).querySelector("img")!.getAttribute("src")).toContain("rev=2");
  });

  it("offers no change of vibe when the policy fixes it", async () => {
    h.api.sessionEnhancement.mockResolvedValue(session({ mode: "guest_selection", canChange: false }));
    flow();
    await choose();
    await screen.findByAltText("Preview of your finished picture");
    expect(screen.queryByRole("button", { name: /Change vibe/ })).toBeNull();
  });

  it("says what the picture really contains when the look could not be applied", async () => {
    h.api.compositionPreview.mockResolvedValue(preview({ status: "color_only" }));
    flow();
    await choose();
    expect(await screen.findByText(/this picture has the colour only/)).toBeTruthy();
  });

  it("a failed preview can be retried, gone back from, or finished without it", async () => {
    h.api.compositionPreview.mockRejectedValueOnce(new Error("disk"));
    flow();
    await choose();
    await screen.findByText("We couldn’t make the preview.");
    expect((screen.getByRole("button", { name: "Looks good" }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByRole("button", { name: "Finish without preview" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByAltText("Preview of your finished picture");
  });

  it("does not offer finishing without a preview when the operator requires previews", async () => {
    h.api.sessionEnhancement.mockResolvedValue(session({ requirePreviews: true }));
    h.api.compositionPreview.mockRejectedValue(new Error("disk"));
    flow();
    await choose();
    await screen.findByText("We couldn’t make the preview.");
    expect(screen.queryByRole("button", { name: "Finish without preview" })).toBeNull();
  });

  it("falls back to the photo as taken, and says so, when its vibe preview fails", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    flow();
    await waitFor(() => expect(tile(0).querySelector("img")!.getAttribute("src")).toContain("/guest/photo"));
    const img = () => tile(0).querySelector("img")!;
    for (let i = 0; i < 3; i++) { fireEvent.error(img()); await act(async () => { await vi.advanceTimersByTimeAsync(1500); }); }
    await waitFor(() => expect(img().getAttribute("src")).toBe("/m/m0/thumb"));
    expect(within(tile(0)).getByText("Shown without the vibe")).toBeTruthy();
    fireEvent.click(tile(0));
    expect(tile(0).getAttribute("aria-pressed")).toBe("true");
  });

  it("never shows one session's look or late preview to the next", async () => {
    let finish: (v: unknown) => void = () => {};
    h.api.compositionPreview.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    const view = flow();
    await choose();
    await waitFor(() => expect(h.api.compositionPreview).toHaveBeenCalled());
    h.api.sessionEnhancement.mockReturnValue(new Promise(() => {}));
    h.S.shoot = snap("REVIEW", { sessionId: "S2", taken: taken(["n0", "n1", "n2", "n3"]) });
    view.rerender(<ShootFlow variant="booth" frame={FRAME} lookId="warm" />);
    await act(async () => { finish(preview()); });
    expect(screen.queryByAltText("Preview of your finished picture")).toBeNull();
    expect(tile(0).getAttribute("aria-pressed")).toBe("false");
    expect(document.body.innerHTML).not.toContain("session=S1");
  });
});
