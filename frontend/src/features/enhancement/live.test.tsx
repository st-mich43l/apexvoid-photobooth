import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { LiveStatus } from "../../shared/types";

const h = vi.hoisted(() => ({
  settings: {} as Record<string, unknown>,
  camera: { liveView: true, state: "liveview", reconnecting: false, device: { name: "c" } } as Record<string, unknown>,
  setSettings: vi.fn(),
  api: { patchSettings: vi.fn(), liveStatus: vi.fn(), startLiveView: vi.fn(), enhancementPresets: vi.fn() },
}));
vi.mock("../../app/state", async () => {
  const { translate } = await import("../../shared/i18n");
  const useApp = () => ({ settings: h.settings, camera: h.camera, previewUrl: "http://x/preview.mjpg", liveUrl: "http://x/live.mjpg", setSettings: h.setSettings, toast: vi.fn() });
  return { useApp, useT: () => ({ t: (k: Parameters<typeof translate>[1]) => translate((h.settings as { language?: string }).language, k) }) };
});
vi.mock("../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => e }));

import { LivePreview } from "../../shared/ui";
import { LivePreviewPanel } from "./LivePreviewPanel";

const live = (over: Record<string, unknown> = {}, language = "en") => ({ language, previewMirror: false, enhancement: { enabled: true, defaultPresetId: "noir-glam", live: { enabled: true, mode: "color", quality: "balanced", adaptiveQuality: true, ...over } } });
const status = (over: Partial<LiveStatus> = {}): LiveStatus => ({
  enabled: true, look: "noir-glam", processing: true, fallback: "", cpuPercent: 62, workingSetMb: 210, peakMb: 260,
  metrics: { running: true, subscribers: 1, level: { name: "balanced", maxShort: 720, maxFps: 24 }, yielding: false, workers: 2, busy: 1, inputFps: 29.9, outputFps: 23.6, processP50: 31, processP95: 44, ageP50: 33, ageP95: 51, decodeMs: 6, scaleMs: 0, gradeMs: 11, encodeMs: 9, dropped: 12, errors: 0, fallbacks: 0, sourceWidth: 1920, sourceHeight: 1080, width: 1280, height: 720 },
  ...over,
});
const src = () => Array.from(document.querySelectorAll("img")).map((i) => i.getAttribute("src"));

beforeEach(() => {
  vi.clearAllMocks();
  h.settings = live();
  h.api.patchSettings.mockResolvedValue({ restartRequired: false });
  h.api.liveStatus.mockResolvedValue(status());
  h.api.enhancementPresets.mockResolvedValue([{ id: "noir-glam", name: "Noir Glam", nameKey: "enhPresetNoirGlam" }]);
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("styled live preview", () => {
  it("uses the styled stream only where asked for and only when the operator switched it on", () => {
    render(<><LivePreview /><LivePreview styled /></>);
    expect(src()).toEqual(["http://x/preview.mjpg", "http://x/live.mjpg"]);
    cleanup();
    h.settings = live({ enabled: false });
    render(<LivePreview styled />);
    expect(src()).toEqual(["http://x/preview.mjpg"]);
  });
  it("shows the camera when the styled stream will not open", () => {
    vi.useFakeTimers();
    render(<LivePreview styled />);
    for (let i = 0; i < 2; i++) {
      fireEvent.error(document.querySelector("img")!);
      act(() => { vi.advanceTimersByTime(1000); });
    }
    expect(src()).toEqual(["http://x/preview.mjpg"]);
  });
  it("tries the styled stream again after the camera comes back", () => {
    vi.useFakeTimers();
    const { rerender } = render(<LivePreview styled />);
    for (let i = 0; i < 2; i++) {
      fireEvent.error(document.querySelector("img")!);
      act(() => { vi.advanceTimersByTime(1000); });
    }
    const connected = h.camera;
    h.camera = { ...connected, liveView: false, state: "disconnected", reconnecting: true };
    rerender(<LivePreview styled />);
    expect(src()).toEqual([]);
    h.camera = connected;
    rerender(<LivePreview styled />);
    expect(src()).toEqual(["http://x/live.mjpg"]);
  });
  it("keeps the mirror setting on the styled stream", () => {
    h.settings = { ...live(), previewMirror: true };
    const { container } = render(<LivePreview styled />);
    expect(container.querySelector(".preview.mirrored img")?.getAttribute("src")).toBe("http://x/live.mjpg");
  });
});

describe("Live preview panel", () => {
  it("is one switch while off, and saves only what changed", async () => {
    h.settings = live({ enabled: false });
    render(<LivePreviewPanel />);
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("button", { name: "Compare with the camera" })).toBeNull();
    fireEvent.click(screen.getByRole("checkbox", { name: "Show the style on the camera preview" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { live: { enabled: true } } }));
    // nothing is asked of the backend or the camera until the comparison is opened
    expect(h.api.liveStatus).not.toHaveBeenCalled();
    expect(h.api.enhancementPresets).not.toHaveBeenCalled();
  });
  it("keeps the other live settings when the answer carries none", async () => {
    render(<LivePreviewPanel />);
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "performance" } });
    await waitFor(() => expect(h.setSettings).toHaveBeenCalled());
    expect(h.setSettings.mock.calls[0][0].enhancement.live).toEqual({ enabled: true, mode: "color", quality: "performance", adaptiveQuality: true, beauty: { allowInBooth: false, maxFaces: 2 } });
    fireEvent.click(screen.getByRole("checkbox", { name: /Lower the quality automatically/ }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenLastCalledWith({ enhancement: { live: { adaptiveQuality: false } } }));
  });
  it("compares the camera with the styled preview and reports the delivered frame rate", async () => {
    render(<LivePreviewPanel />);
    fireEvent.click(screen.getByRole("button", { name: "Compare with the camera" }));
    expect(src()).toEqual(["http://x/preview.mjpg", "http://x/live.mjpg"]);
    expect(await screen.findByText("Noir Glam · 24 frames per second")).toBeTruthy();
    const diagnostics = document.querySelector("details.live-diagnostics") as HTMLDetailsElement;
    expect(diagnostics.open).toBe(false);
    expect(diagnostics.textContent).toContain("1920×1080 → 1280×720");
    expect(diagnostics.textContent).toContain("30 → 24");
  });
  it("says plainly when the camera is shown instead of the style, in both languages", async () => {
    for (const [language, fallback, text] of [["en", "overload", /cannot keep up/], ["en", "error", /could not be applied/], ["vi", "overload", /xử lý không kịp/]] as const) {
      h.settings = live({}, language);
      h.api.liveStatus.mockResolvedValue(status({ fallback, processing: false }));
      render(<LivePreviewPanel />);
      fireEvent.click(screen.getByRole("button", { name: /Compare with the camera|So sánh với máy ảnh/ }));
      expect(await screen.findByText(text)).toBeTruthy();
      cleanup();
    }
  });
});

describe("live skin retouch (experimental)", () => {
  const beautyOn = { enabled: true, profile: "soft", protectSkinColors: true, smoothing: .4, toneBalance: .3, illumination: .15, texturePreservation: .75, rednessCorrection: .2 };
  const withBeauty = (over: Record<string, unknown> = {}, beauty: Record<string, unknown> = beautyOn, language = "en") => {
    const base = live(over, language) as { enhancement: Record<string, unknown> };
    return { ...base, enhancement: { ...base.enhancement, beauty } };
  };
  const beautyMetrics = (over: Record<string, unknown> = {}) => ({
    requested: true, active: true, available: true, stage: 0, maxFaces: 2, faces: 1, p50: 3.2, p95: 6.8, frames: 120, facesEnhanced: 118, rejected: 9, reasons: { hold_changed: 6, hold_tilted: 3 }, steps: 0, ...over,
  });

  it("offers the three modes, marks the saved one and saves a change on its own", async () => {
    h.settings = withBeauty();
    render(<LivePreviewPanel />);
    const group = screen.getByRole("radiogroup", { name: "The preview shows" });
    const radios = Array.from(group.querySelectorAll("[role=radio]")).map((r) => [r.textContent, r.getAttribute("aria-checked")]);
    expect(radios).toEqual([["Colour style", "true"], ["Skin retouch", "false"], ["Colour and skin retouch", "false"]]);
    expect(screen.queryByText("Experimental")).toBeNull(); // the retouch is not on: nothing to warn about
    fireEvent.click(screen.getByRole("radio", { name: "Colour and skin retouch" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { live: { mode: "both" } } }));
    fireEvent.click(screen.getByRole("radio", { name: "Colour style" })); // already chosen: nothing to save
    expect(h.api.patchSettings).toHaveBeenCalledTimes(1);
  });

  it("says that it is experimental, which controls it uses, and what is applied", () => {
    h.settings = withBeauty({ mode: "both" });
    render(<LivePreviewPanel />);
    expect(screen.getByText("Experimental")).toBeTruthy();
    expect(screen.getByText(/Applied: smoothing 40% · texture 75% · tone 30% · redness 20% · light 15%/)).toBeTruthy();
    expect(screen.getByText(/uses the Beauty controls above/)).toBeTruthy();
  });

  it("warns that nothing is retouched while no skin profile is applied", () => {
    h.settings = withBeauty({ mode: "beauty" }, { ...beautyOn, enabled: false, profile: "off" });
    render(<LivePreviewPanel />);
    expect(screen.getByText(/No skin profile is applied/)).toBeTruthy();
  });

  it("saves the number of faces and the booth permission as nested fields", async () => {
    h.settings = withBeauty({ mode: "both" });
    render(<LivePreviewPanel />);
    fireEvent.click(screen.getByRole("radio", { name: "One" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenLastCalledWith({ enhancement: { live: { beauty: { maxFaces: 1 } } } }));
    const booth = screen.getByRole("checkbox", { name: /guest's preview in Booth Mode/ }) as HTMLInputElement;
    expect(booth.checked).toBe(false); // off unless the operator turns it on
    fireEvent.click(booth);
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenLastCalledWith({ enhancement: { live: { beauty: { allowInBooth: true } } } }));
  });

  it("keeps the colour-only panel as it was: no retouch controls", () => {
    h.settings = withBeauty({ mode: "color" });
    render(<LivePreviewPanel />);
    expect(screen.queryByRole("radiogroup", { name: "Faces retouched" })).toBeNull();
    expect(screen.queryByText(/Booth Mode/)).toBeNull();
  });

  it("shows the retouch diagnostics only when asked for, and why it is not running", async () => {
    h.settings = withBeauty({ mode: "both" });
    h.api.liveStatus.mockResolvedValue(status({ requestedMode: "both", effectiveMode: "color", metrics: { ...status().metrics!, beauty: beautyMetrics({ active: false, available: false, reason: "models_unavailable", faces: 0 }) } }));
    render(<LivePreviewPanel />);
    expect(screen.queryByText("Skin retouch", { selector: "summary" })).toBeNull();
    fireEvent.click(screen.getByText("Compare with the camera"));
    const summary = await screen.findByText("Skin retouch", { selector: "summary" });
    const dl = summary.parentElement!.querySelector("dl")!;
    expect(dl.textContent).toContain("Colour and skin retouch"); // chosen
    expect(dl.textContent).toContain("Colour style");           // showing now
    expect(dl.textContent).toContain("not available");
    expect(dl.textContent).toContain("hold_changed 6");
    expect(dl.textContent).toContain("the face models are not available on this PC");
  });

  it("is available in Vietnamese", () => {
    h.settings = withBeauty({ mode: "both" }, beautyOn, "vi");
    render(<LivePreviewPanel />);
    expect(screen.getByRole("radiogroup", { name: "Hình xem trước hiển thị" })).toBeTruthy();
    expect(screen.getByText("Thử nghiệm")).toBeTruthy();
    expect(screen.getByRole("radio", { name: "Kiểu màu và làm đẹp da" }).getAttribute("aria-checked")).toBe("true");
  });
});

