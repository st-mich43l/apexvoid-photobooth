import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EnhancementPreset, Settings, StudioLook, StudioPreview } from "../../../shared/types";

const h = vi.hoisted(() => {
  const listeners = new Set<() => void>();
  const state = { app: {} as Record<string, unknown> };
  return {
    state, listeners,
    update(patch: Record<string, unknown>) { state.app = { ...state.app, ...patch }; listeners.forEach((f) => f()); },
    preload: vi.fn(),
    api: {
      renderStudioPreview: vi.fn(), analyzeStudioSource: vi.fn(), applyStudioLook: vi.fn(), enhancementPresets: vi.fn(),
      resolveEnhancementSource: vi.fn(), listEnhancementSources: vi.fn(), skinEnhancementStatus: vi.fn(), recheckSkinEnhancement: vi.fn(), guestOptions: vi.fn(),
    },
  };
});
vi.mock("../../../app/state", async () => {
  const { useSyncExternalStore } = await import("react");
  const { translate, formatTranslation } = await import("../../../shared/i18n");
  const useApp = () => useSyncExternalStore((f) => { h.listeners.add(f); return () => h.listeners.delete(f); }, () => h.state.app);
  const useT = () => {
    const language = (useApp().settings as { language?: string }).language;
    return { t: (k: Parameters<typeof translate>[1]) => translate(language, k), tf: (k: Parameters<typeof translate>[1], v: Record<string, string | number>) => formatTranslation(language, k, v) };
  };
  return { useApp, useT };
});
vi.mock("../../../shared/api", () => {
  class AppError extends Error { action = ""; code?: string; constructor(m: string, action = "", code?: string) { super(m); this.action = action; this.code = code; } }
  return { api: h.api, AppError, toAppError: (e: unknown) => (e instanceof AppError ? e : new AppError(e instanceof Error ? e.message : String(e))) };
});
vi.mock("./preload", () => ({ preload: h.preload }));
import { beautyProfiles } from "../presets";
import { EnhancementStudio, type LeaveGuard } from "./EnhancementStudio";
import { actualPixels, FIT, focusOn, panBy, place, settle, zoomAt } from "./view";

const preset = (id: string, nameKey: string, def: number): EnhancementPreset => ({ id, version: 1, nameKey, category: "portrait", builtin: true, defaultIntensity: def, colorProfile: "srgb" });
const presets = [preset("original", "enhPresetOriginal", 1), preset("seoul-soft", "enhPresetSeoulSoft", 0.8), preset("noir-glam", "enhPresetNoirGlam", 1),
  { id: "lut-abc", version: 1, name: "My Film", category: "custom", builtin: false, defaultIntensity: 1, colorProfile: "srgb" } as EnhancementPreset];

type Req = { source: string; look: StudioLook; width: number; seq: number };
const rendered = (req: Req, extra: Partial<StudioPreview> = {}): StudioPreview => {
  const { look } = req;
  const graded = look.enabled && look.defaultPresetId !== "original" && look.defaultIntensity > 0;
  return {
    seq: req.seq, superseded: false, source: req.source, sourceRevision: `rev-${req.source}`, beforeKey: `before-${req.source}-${req.width}`,
    afterKey: `after-${req.source}-${req.width}-${req.seq}`, width: req.width || 1920, height: (req.width || 1920) * 2 / 3, sourceWidth: 1920, sourceHeight: 1280,
    fullResolution: req.width === 0, configHash: "c0ffee", processingVersion: "pe2.4", analysisRecipe: "canon2",
    color: { applied: graded, presetId: look.enabled ? look.defaultPresetId : "original", intensity: look.defaultIntensity },
    beauty: { requested: look.beauty.enabled, applied: look.beauty.enabled, config: look.beauty }, faces: look.beauty.enabled ? 2 : -1,
    analysisMs: 5, renderMs: 7, cached: false, ...extra,
  };
};
const requests = (): Req[] => h.api.renderStudioPreview.mock.calls.map((c) => c[0] as Req);
const last = () => requests()[requests().length - 1];
const look = (e: Partial<StudioLook> = {}): StudioLook => ({ enabled: true, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, beauty: { ...beautyProfiles.off }, ...e });
const saved = (e: Partial<StudioLook> = {}, language = "en") => ({ language, enhancement: { allowGuestSelection: false, ...look(e) } }) as unknown as Settings;

beforeEach(() => {
  h.state.app = {
    settings: saved(), boot: { mediaBase: "http://127.0.0.1:9", mediaToken: "tok" }, libraryVersion: 0, toast: vi.fn(),
    mediaUrl: (id: string) => `http://127.0.0.1:9/media/${id}`,
    setSettings: (next: Settings | ((s: Settings) => Settings)) => h.update({ settings: typeof next === "function" ? next(h.state.app.settings as Settings) : next }),
  };
  for (const f of Object.values(h.api)) f.mockReset();
  h.preload.mockReset().mockResolvedValue(undefined);
  h.api.enhancementPresets.mockResolvedValue(presets);
  h.api.resolveEnhancementSource.mockImplementation(async (s: string) => ({ id: s === "latest" ? "M2" : s, kind: "photo" }));
  h.api.listEnhancementSources.mockResolvedValue([{ id: "sample", kind: "sample" }, { id: "M2", kind: "photo", capturedAt: "2026-12-01T10:00:00Z", width: 1920, height: 1280 }, { id: "M1", kind: "photo", capturedAt: "2026-11-30T10:00:00Z", width: 1920, height: 1280 }]);
  h.api.skinEnhancementStatus.mockResolvedValue({ state: "ready" });
  h.api.guestOptions.mockResolvedValue({ mode: "operator_locked", looks: [], defaultLookId: "", sample: "" });
  h.api.renderStudioPreview.mockImplementation(async (r: Req) => rendered(r));
  h.api.analyzeStudioSource.mockResolvedValue({ source: "M2", sourceRevision: "rev-M2", faces: [{ x: 0.1, y: 0.2, w: 0.2, h: 0.3, confidence: 0.9 }], skinCoverage: 0.12, analysisMs: 30, cached: false });
});
afterEach(cleanup);

const canvas = () => screen.getByRole("group", { name: /^Photo comparison/ });
const pictures = () => [...canvas().querySelectorAll<HTMLImageElement>(".es-layer > img:not(.es-overlay)")].map((i) => i.getAttribute("src")!);
const applied = () => screen.getByRole("list", { name: "What this picture contains" });
const apply = () => screen.getByRole("button", { name: "Apply to Booth" }) as HTMLButtonElement;
const revert = () => screen.getByRole("button", { name: "Revert" }) as HTMLButtonElement;
const intensity = () => screen.getByRole("slider", { name: "Intensity" }) as HTMLInputElement;
const open = async (leave?: LeaveGuard) => { const r = render(<EnhancementStudio leave={leave} />); await waitFor(() => expect(pictures()).toHaveLength(2)); return r; };

describe("source", () => {
  it("resolves the latest photo once to a fixed identity and never changes it by itself", async () => {
    await open();
    expect(last().source).toBe("M2");
    expect(requests().every((r) => r.source !== "latest")).toBe(true);
    expect(screen.getByText(/Working on the photo from/).textContent).toContain("1920 × 1280");
    // a new capture changes the library: the studio renders the same photo again, not the new one
    h.api.resolveEnhancementSource.mockResolvedValue({ id: "M3", kind: "photo" });
    const before = requests().length;
    act(() => h.update({ libraryVersion: 1 }));
    await waitFor(() => expect(requests().length).toBeGreaterThan(before));
    expect(last().source).toBe("M2");
    expect(h.api.resolveEnhancementSource).toHaveBeenCalledTimes(1);
  });

  it("chooses a specific photo or the sample, and compares that source only", async () => {
    await open();
    fireEvent.click(screen.getByRole("radio", { name: /Photo from .*Nov 30/ }));
    await waitFor(() => expect(pictures()[0]).toContain("before-M1-"));
    expect(pictures()[1]).toContain("after-M1-");
    fireEvent.click(screen.getByRole("button", { name: "Sample" }));
    await waitFor(() => expect(pictures()[0]).toContain("before-sample-"));
    expect(pictures()[1]).toContain("after-sample-");
    expect(screen.getByText(/Working on the sample scene/)).toBeTruthy();
  });

  it("reports a photo that is gone and offers the sample", async () => {
    h.api.renderStudioPreview.mockImplementation(async (r: Req) => { if (r.source !== "sample") throw new Error("That photo is not available any more."); return rendered(r); });
    render(<EnhancementStudio />);
    await screen.findByText("That photo is not available any more.");
    fireEvent.click(screen.getByRole("button", { name: "Use the sample" }));
    await waitFor(() => expect(pictures()).toHaveLength(2));
    expect(screen.queryByText("That photo is not available any more.")).toBeNull();
  });
});

describe("booth guest choice", () => {
  it("says the look does not reach guests' photos only while they pick their own", async () => {
    await open();
    expect(screen.queryByText(/Guest choice is on/)).toBeNull();
    cleanup();
    h.api.guestOptions.mockResolvedValue({ mode: "guest_selection", looks: [], defaultLookId: "warm", sample: "" });
    await open();
    expect(await screen.findByText(/booth guests pick their own look/)).toBeTruthy();
  });
});

describe("colour and skin are independent", () => {
  it.each([
    ["Original, no skin", { defaultPresetId: "original" }, "off", "Colour: unchanged", "Skin: off"],
    ["Original with skin", { defaultPresetId: "original" }, "natural", "Colour: unchanged", "Skin: Natural · faces: 2"],
    ["colour off with skin", { enabled: false }, "soft", "Colour: unchanged", "Skin: Soft · faces: 2"],
    ["colour off, no skin", { enabled: false }, "off", "Colour: unchanged", "Skin: off"],
    ["colour only", {}, "off", "Colour: Seoul Soft · 80%", "Skin: off"],
    ["colour and skin", {}, "studio", "Colour: Seoul Soft · 80%", "Skin: Studio · faces: 2"],
    ["zero intensity with skin", { defaultIntensity: 0 }, "natural", "Colour: unchanged", "Skin: Natural · faces: 2"],
  ] as const)("%s", async (_name, colour, profile, colourText, skinText) => {
    h.state.app.settings = saved({ ...colour, beauty: { ...beautyProfiles[profile] } });
    await open();
    expect(last().look).toEqual(look({ ...colour, beauty: { ...beautyProfiles[profile] } }));
    expect(within(applied()).getByText(colourText)).toBeTruthy();
    expect(within(applied()).getByText(skinText)).toBeTruthy();
  });

  it("describes what the render did, not what was asked for", async () => {
    h.state.app.settings = saved({ beauty: { ...beautyProfiles.natural } });
    h.api.renderStudioPreview.mockImplementation(async (r: Req) => rendered(r, { beauty: { requested: true, applied: false, reason: "no_face_detected", config: r.look.beauty }, faces: 0 }));
    await open();
    expect(within(applied()).getByText("Skin: not applied. No face was found.")).toBeTruthy();
  });

  it("keeps the description with the picture on screen until the next picture has loaded", async () => {
    await open();
    let loaded!: () => void;
    h.preload.mockImplementationOnce(() => new Promise<void>((r) => { loaded = r; }));
    const shown = pictures()[1];
    fireEvent.click(screen.getByRole("radio", { name: "Noir Glam" }));
    await screen.findByText(/still shows the previous settings/);
    await waitFor(() => expect(loaded).toBeTruthy());
    expect(pictures()[1]).toBe(shown);
    expect(within(applied()).getByText("Colour: Seoul Soft · 80%")).toBeTruthy();
    await act(async () => loaded());
    expect(pictures()[1]).not.toBe(shown);
    expect(within(applied()).getByText("Colour: Noir Glam · 80%")).toBeTruthy();
  });
});

describe("rendering", () => {
  it("ignores an older answer that arrives after a newer one", async () => {
    await open();
    const waiting: Array<{ req: Req; done: () => void }> = [];
    h.api.renderStudioPreview.mockImplementation((req: Req) => new Promise((resolve) => waiting.push({ req, done: () => resolve(rendered(req)) })));
    fireEvent.click(screen.getByRole("radio", { name: "Noir Glam" }));
    await waitFor(() => expect(waiting).toHaveLength(1));
    fireEvent.click(screen.getByRole("radio", { name: "My Film" }));
    await waitFor(() => expect(waiting).toHaveLength(2));
    expect(waiting[1].req.seq).toBeGreaterThan(waiting[0].req.seq);
    await act(async () => waiting[1].done());
    await act(async () => waiting[0].done());
    expect(pictures()[1]).toContain(`-${waiting[1].req.seq}`);
    expect(within(applied()).getByText("Colour: My Film · 80%")).toBeTruthy();
  });

  it("renders small and one at a time while a slider is dragged, then large when it is released", async () => {
    await open();
    expect(last().width).toBe(1280);
    const waiting: Array<() => void> = [];
    h.api.renderStudioPreview.mockImplementation((req: Req) => new Promise((resolve) => waiting.push(() => resolve(rendered(req)))));
    const start = requests().length;
    fireEvent.pointerDown(intensity());
    fireEvent.change(intensity(), { target: { value: "60" } });
    await waitFor(() => expect(requests().length).toBe(start + 1));
    expect(last().width).toBe(480);
    for (const v of ["55", "50", "45"]) fireEvent.change(intensity(), { target: { value: v } });
    await new Promise((r) => setTimeout(r, 250));
    expect(requests().length).toBe(start + 1); // still waiting for the first: no pile-up
    await act(async () => waiting[0]());
    await waitFor(() => expect(requests().length).toBe(start + 2));
    expect(last().look.defaultIntensity).toBe(0.45);
    fireEvent.pointerUp(intensity());
    await waitFor(() => expect(last().width).toBe(1280));
    expect(last().look.defaultIntensity).toBe(0.45);
    expect(h.api.applyStudioLook).not.toHaveBeenCalled(); // moving a slider never writes booth settings
  });

  it("renders again once if the image was gone, and offers a manual retry after a failure", async () => {
    h.preload.mockRejectedValueOnce(new Error("404"));
    await open();
    expect(requests()).toHaveLength(2);
    h.api.renderStudioPreview.mockRejectedValueOnce(new Error("The preview could not be made."));
    fireEvent.click(screen.getByRole("radio", { name: "Noir Glam" }));
    await screen.findByText("The preview could not be made.");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(pictures()).toHaveLength(2));
  });
});

describe("comparison", () => {
  it("offers split, side by side, enhanced and original from the same render", async () => {
    await open();
    const [before, after] = pictures();
    fireEvent.click(screen.getByRole("radio", { name: "Side by side" }));
    expect(pictures()).toEqual([before, after]);
    expect(canvas().querySelectorAll(".es-pane")).toHaveLength(2);
    fireEvent.click(screen.getByRole("radio", { name: "Enhanced only" }));
    expect(pictures()).toEqual([after]);
    fireEvent.click(screen.getByRole("radio", { name: "Original only" }));
    expect(pictures()).toEqual([before]);
  });

  it("moves the split divider from the keyboard", async () => {
    await open();
    const divider = screen.getByRole("slider", { name: "Comparison divider" });
    fireEvent.keyDown(divider, { key: "ArrowRight" });
    expect(divider.getAttribute("aria-valuenow")).toBe("52");
    expect(canvas().querySelector<HTMLElement>('.es-sheet[data-which="after"]')!.style.clipPath).toMatch(/^inset\(0(px)? 0(px)? 0(px)? 52%\)$/);
    fireEvent.keyDown(divider, { key: "Home" });
    expect(divider.getAttribute("aria-valuenow")).toBe("0");
    fireEvent.keyDown(divider, { key: "End" });
    expect(divider.getAttribute("aria-valuenow")).toBe("100");
  });

  it("asks for a full-resolution render before showing actual pixels, and says which is on screen", async () => {
    await open();
    expect(within(applied()).getByText("Preview 1280 × 853.3333333333334")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "1:1" }));
    await waitFor(() => expect(last().width).toBe(0));
    await within(applied()).findByText("Full resolution 1920 × 1280");
    // the next adjustment goes back to a preview
    fireEvent.click(screen.getByRole("radio", { name: "Noir Glam" }));
    await within(applied()).findByText(/^Preview 1280/);
  });

  it("keeps both panes at the same zoom and position", async () => {
    const width = vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(600);
    const height = vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
    await open();
    fireEvent.click(screen.getByRole("radio", { name: "Side by side" }));
    const boxes = () => [...canvas().querySelectorAll<HTMLElement>(".es-layer")].map((l) => `${l.style.left} ${l.style.top} ${l.style.width} ${l.style.height}`);
    const fitted = boxes()[0];
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    fireEvent.keyDown(canvas(), { key: "ArrowRight" });
    fireEvent.click(screen.getByRole("button", { name: "Face detail" }));
    await waitFor(() => expect(boxes()[0]).not.toBe(fitted));
    expect(boxes()[0]).toBe(boxes()[1]);
    fireEvent.click(screen.getByRole("button", { name: "Fit" }));
    expect(boxes()).toEqual([fitted, fitted]);
    width.mockRestore(); height.mockRestore();
  });
});

describe("zoom and pan", () => {
  const pane = { w: 600, h: 600 }, image = { w: 1200, h: 800 };
  it("fits, zooms around a point, never leaves a gap and finds actual pixels and faces", () => {
    expect(place(FIT, pane, image)).toEqual({ left: 0, top: 100, width: 600, height: 400 });
    const zoomed = zoomAt(FIT, pane, image, 4, 150, 300);
    const box = place(zoomed, pane, image);
    expect((150 - box.left) / box.width).toBeCloseTo(0.25);
    const far = panBy(zoomed, pane, image, 10_000, 10_000);
    expect(place(far, pane, image)).toMatchObject({ left: 0, top: 0 });
    expect(settle({ zoom: 99, x: 0.5, y: 0.5 }, pane, image).zoom).toBe(16);
    expect(place(actualPixels(FIT, pane, image, 1), pane, image).width).toBe(1200);
    expect(place(actualPixels(FIT, pane, image, 2), pane, image).width).toBe(600);
    const face = place(focusOn({ x: 0.4, y: 0.4, w: 0.2, h: 0.2 }, pane, image), pane, image);
    expect(face.left + 0.5 * face.width).toBeCloseTo(300);
    expect(face.top + 0.5 * face.height).toBeCloseTo(300);
  });
});

describe("draft, saved and apply", () => {
  it("edits a draft, reverts it, and applies one validated update", async () => {
    await open();
    expect(apply().disabled).toBe(true);
    fireEvent.change(intensity(), { target: { value: "40" } });
    expect(screen.getByText("Unsaved changes")).toBeTruthy();
    fireEvent.click(revert());
    expect(intensity().value).toBe("80");
    expect(screen.getByText("Matches the booth settings")).toBeTruthy();
    fireEvent.change(intensity(), { target: { value: "40" } });
    h.api.applyStudioLook.mockImplementation(async (_base: StudioLook, next: StudioLook) => ({ conflict: false, saved: next }));
    fireEvent.click(apply());
    await screen.findByText("Matches the booth settings");
    expect(h.api.applyStudioLook).toHaveBeenCalledTimes(1);
    expect(h.api.applyStudioLook).toHaveBeenCalledWith(look(), look({ defaultIntensity: 0.4 }));
    expect((h.state.app.settings as Settings).enhancement?.defaultIntensity).toBe(0.4);
  });

  it("keeps the draft when saving fails", async () => {
    await open();
    fireEvent.change(intensity(), { target: { value: "30" } });
    h.api.applyStudioLook.mockRejectedValue(new Error("The disk is full."));
    fireEvent.click(apply());
    await screen.findByText("The disk is full.");
    expect(intensity().value).toBe("30");
    expect(apply().disabled).toBe(false);
  });

  it("follows outside changes when clean, and asks when there is a draft", async () => {
    await open();
    act(() => h.update({ settings: saved({ defaultIntensity: 0.5 }) }));
    await waitFor(() => expect(intensity().value).toBe("50"));
    fireEvent.change(intensity(), { target: { value: "20" } });
    act(() => h.update({ settings: saved({ defaultPresetId: "noir-glam", defaultIntensity: 0.9 }) }));
    await screen.findByText("The booth settings were changed elsewhere while you were editing.");
    expect(intensity().value).toBe("20");
    expect(apply().disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Keep my draft" }));
    h.api.applyStudioLook.mockImplementation(async (_b: StudioLook, next: StudioLook) => ({ conflict: false, saved: next }));
    fireEvent.click(apply());
    await waitFor(() => expect(h.api.applyStudioLook).toHaveBeenCalled());
    expect(h.api.applyStudioLook.mock.calls[0][0]).toEqual(look({ defaultPresetId: "noir-glam", defaultIntensity: 0.9 }));
  });

  it("does not overwrite when the backend finds the settings have moved", async () => {
    await open();
    fireEvent.change(intensity(), { target: { value: "20" } });
    h.api.applyStudioLook.mockResolvedValue({ conflict: true, saved: look({ defaultIntensity: 0.7 }) });
    fireEvent.click(apply());
    await screen.findByText(/changed elsewhere/);
    expect(intensity().value).toBe("20");
    fireEvent.click(screen.getByRole("button", { name: "Use the saved settings" }));
    expect(intensity().value).toBe("70");
  });

  it("resets to the style's and the profile's own values", async () => {
    h.state.app.settings = saved({ defaultIntensity: 0.3, beauty: { ...beautyProfiles.soft, smoothing: 0.9 } });
    await open();
    expect(screen.getByText("Soft (customized)", { selector: "summary span" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Style default (80%)" }));
    expect(intensity().value).toBe("80");
    fireEvent.click(screen.getByRole("button", { name: "Reset to Soft values" }));
    expect((screen.getByRole("slider", { name: "Smoothing" }) as HTMLInputElement).value).toBe("40");
    expect(screen.queryByText("Soft (customized)", { selector: "summary span" })).toBeNull();
  });

  it("asks before leaving with unsaved changes", async () => {
    const leave: LeaveGuard = { current: null };
    await open(leave);
    expect(leave.current).toBeNull();
    fireEvent.change(intensity(), { target: { value: "10" } });
    const go = vi.fn();
    act(() => leave.current!(go));
    const dialog = screen.getByRole("dialog", { name: "Unsaved changes" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Stay" }));
    expect(go).not.toHaveBeenCalled();
    act(() => leave.current!(go));
    h.api.applyStudioLook.mockRejectedValueOnce(new Error("nope"));
    fireEvent.click(screen.getByRole("button", { name: "Apply and leave" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(go).not.toHaveBeenCalled();
    act(() => leave.current!(go));
    fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(go).toHaveBeenCalledTimes(1);
    expect(intensity().value).toBe("80");
  });
});

describe("skin runtime and inspector", () => {
  it("keeps colour usable and Off selectable when skin enhancement is unavailable, and can check again", async () => {
    h.state.app.settings = saved({ beauty: { ...beautyProfiles.natural } });
    h.api.skinEnhancementStatus.mockResolvedValue({ state: "unavailable" });
    h.api.renderStudioPreview.mockImplementation(async (r: Req) => rendered(r, r.look.beauty.enabled ? { beauty: { requested: true, applied: false, reason: "beauty_unavailable", config: r.look.beauty }, faces: -1 } : {}));
    await open();
    await screen.findByText("Unavailable");
    expect(screen.getByText("Experimental")).toBeTruthy();
    expect(within(applied()).getByText("Skin: not applied. Skin enhancement is unavailable.")).toBeTruthy();
    const group = screen.getByRole("radiogroup", { name: "Beauty profile" });
    expect((within(group).getByRole("radio", { name: "Soft" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(within(group).getByRole("radio", { name: "Off" }));
    await within(applied()).findByText("Skin: off");
    expect(within(applied()).getByText("Colour: Seoul Soft · 80%")).toBeTruthy();
    h.api.recheckSkinEnhancement.mockResolvedValue({ state: "ready" });
    fireEvent.click(screen.getByRole("button", { name: "Check again" }));
    await screen.findByText("Ready", { selector: ".badge" });
    expect(h.api.recheckSkinEnhancement).toHaveBeenCalled();
  });

  it("analyses nothing until the inspector is opened, then shows boxes and overlays", async () => {
    await open();
    expect(h.api.analyzeStudioSource).not.toHaveBeenCalled();
    const details = screen.getByText("Analysis inspector").closest("details")!;
    expect(details.open).toBe(false);
    details.open = true;
    fireEvent(details, new Event("toggle"));
    await screen.findByText("12.0%");
    expect(canvas().querySelector(".es-face")).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: "Skin mask" }));
    expect(canvas().querySelector<HTMLImageElement>('.es-overlay[data-layer="mask"]')!.src).toContain("/enhance/overlay?src=M2&layer=mask&t=tok");
  });
});

it("is fully usable in Vietnamese", async () => {
  h.state.app.settings = saved({}, "vi");
  render(<EnhancementStudio />);
  await screen.findByRole("button", { name: "Áp dụng cho Booth" });
  expect(screen.getByRole("radiogroup", { name: "Chế độ so sánh" })).toBeTruthy();
  await screen.findByText("Màu: Seoul Soft · 80%");
});

it("stacks canvas above adjustments on portrait and narrow screens", async () => {
  // the project has no @types/node; the tests run in node, so read the stylesheet from disk
  // @ts-ignore
  const { readFileSync } = (await import("node:fs")) as { readFileSync: (p: string, e: string) => string };
  const css = readFileSync(`${(globalThis as unknown as { process: { cwd(): string } }).process.cwd()}/src/features/enhancement/studio/studio.css`, "utf8");
  const portrait = css.slice(css.indexOf("@media (orientation: portrait)"));
  expect(portrait).toContain('"sources" "toolbar" "stage" "status" "panel" "save"');
});
