import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Settings } from "../../../shared/types";

const h = vi.hoisted(() => ({ S: {} as Record<string, unknown>, api: { patchSettings: vi.fn(), saveSettings: vi.fn(), enhancementPresets: vi.fn(), importEnhancementLUT: vi.fn(), removeEnhancementPreset: vi.fn(), listMedia: vi.fn(), skinEnhancementStatus: vi.fn(), resolveEnhancementSource: vi.fn() } }));
vi.mock("../../../app/state", () => ({ useApp: () => h.S }));
vi.mock("../../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => Object.assign(new Error(String(e)), { action: "" }) }));
vi.mock("../MigrationDialog", () => ({ MigrationDialog: () => null }));
import { SettingsPage } from "./Settings";

const base = (): Settings => ({ mediaDir: "", countdownSeconds: 3, shots: 4, templateId: "plain.strip4", outputDpi: 300, previewMirror: false, autoReconnect: true, enableMock: false, printerName: "",
  photoCamera: { id: "", name: "", driver: "", usbId: "" }, videoCamera: { id: "", name: "", driver: "", usbId: "" }, kioskPinSet: false, video: { width: 1280, height: 720, fps: 30, maxSeconds: 30 } } as unknown as Settings);

const builtin = (id: string, nameKey: string, defaultIntensity = 0.8) => ({ id, version: 1, nameKey, descriptionKey: nameKey + "Desc", category: "portrait", builtin: true, defaultIntensity, colorProfile: "srgb" });
const presets = [builtin("original", "enhPresetOriginal", 1), builtin("seoul-soft", "enhPresetSeoulSoft"), builtin("noir-glam", "enhPresetNoirGlam", 1),
  { id: "lut-abc", version: 1, name: "My Film", category: "custom", builtin: false, defaultIntensity: 1, colorProfile: "srgb", lut: { sha256: "a".repeat(64), amount: 1 } }];

let view: ReturnType<typeof render>;
const set = (s: Settings) => { h.S.settings = s; view.rerender(<SettingsPage />); };

beforeEach(() => {
  h.S = { settings: base(), setSettings: vi.fn(), toast: vi.fn(), bumpLibrary: vi.fn(), location: { path: "C:\\Docs", source: "default", defaultPath: "C:\\Docs", legacyPath: "", migrationPending: false, restartRequired: false, warning: "", configPath: "C:\\cfg", freeBytes: 5e10 } };
  h.api.enhancementPresets.mockReset().mockResolvedValue(presets);
  h.api.listMedia.mockReset().mockResolvedValue([]);
  h.api.skinEnhancementStatus.mockReset().mockResolvedValue({ state: "ready", version: "pe2.4" });
  h.api.resolveEnhancementSource.mockReset().mockRejectedValue(new Error("no photo"));
  h.api.importEnhancementLUT.mockReset();
  h.api.removeEnhancementPreset.mockReset();
  h.api.patchSettings.mockReset().mockImplementation(async (p: Partial<Settings>) => ({ restartRequired: false, settings: { ...(h.S.settings as Settings), ...p } }));
  view = render(<SettingsPage />);
});
afterEach(cleanup);

describe("Settings: a stale copy can never overwrite newer preferences", () => {
  it("saves only what this page changed", async () => {
    fireEvent.change(screen.getByLabelText(/Countdown/), { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledTimes(1));
    expect(h.api.patchSettings).toHaveBeenCalledWith({ countdownSeconds: 5 });
    expect(h.api.saveSettings).not.toHaveBeenCalled();
  });

  it("a background update (camera chosen elsewhere, frame preselected) is kept while the page has unsaved edits", async () => {
    fireEvent.change(screen.getByLabelText(/Countdown/), { target: { value: "6" } });
    // meanwhile another page changed other preferences
    set({ ...base(), templateId: "rose.strip4", printerName: "Lab", photoCamera: { id: "c1", name: "Cam", driver: "uvc", usbId: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalled());
    // only the countdown is sent: the newer template/printer/camera are never rolled back by this stale page
    expect(h.api.patchSettings).toHaveBeenCalledWith({ countdownSeconds: 6 });
  });

  it("an untouched page simply follows background updates and shows nothing to save", () => {
    set({ ...base(), countdownSeconds: 8 });
    expect((screen.getByLabelText(/Countdown/) as HTMLInputElement).value).toBe("8");
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
  });

  it("shows the matte action panel and unsaved indicator only after a change", () => {
    expect(screen.queryByRole("button", { name: "Save settings" })).toBeNull();
    fireEvent.change(screen.getByLabelText(/Countdown/), { target: { value: "5" } });
    expect(screen.getByText("Unsaved changes")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Save settings" })).toBeTruthy();
  });
});

describe("Settings: photo enhancement", () => {
  it("is off by default for settings saved before PE-1 and saves the whole enhancement object", async () => {
    const enable = await screen.findByRole("checkbox", { name: "Enhance the photos of new sessions" }) as HTMLInputElement;
    expect(enable.checked).toBe(false);
    expect(screen.getByText(/Off: photos are framed exactly as captured/)).toBeTruthy();
    fireEvent.click(enable);
    fireEvent.click(screen.getByRole("button", { name: "Save settings" }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { enabled: true } }));
  });

  it("lists translated built-in styles and custom names, and choosing a style takes its default intensity", async () => {
    const select = screen.getByLabelText("Default style") as HTMLSelectElement;
    await waitFor(() => expect(select.querySelectorAll("option").length).toBe(4));
    expect([...select.querySelectorAll("option")].map((o) => o.textContent)).toEqual(["Original", "Seoul Soft", "Noir Glam", "My Film"]);
    fireEvent.change(select, { target: { value: "noir-glam" } });
    expect((screen.getByRole("slider", { name: /Intensity/ }) as HTMLInputElement).value).toBe("100");
    expect(screen.getByText("Luxury black and white: deep blacks, luminous highlights.")).toBeTruthy();
    fireEvent.change(screen.getByRole("slider", { name: /Intensity/ }), { target: { value: "55" } });
    expect(screen.getByText("55%")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Reset to defaults" }));
    expect(select.value).toBe("seoul-soft");
    expect((screen.getByRole("slider", { name: /Intensity/ }) as HTMLInputElement).value).toBe("80");
  });

  it("imports a .cube LUT and selects the new style", async () => {
    h.api.importEnhancementLUT.mockResolvedValue({ id: "lut-new", version: 1, name: "Warm", category: "custom", builtin: false, defaultIntensity: 1, colorProfile: "srgb" });
    const input = document.querySelector("input[type=file]") as HTMLInputElement;
    const f = new File(["LUT_3D_SIZE 2\n"], "Warm.cube");
    Object.defineProperty(f, "arrayBuffer", { value: async () => new TextEncoder().encode("LUT_3D_SIZE 2\n").buffer });
    fireEvent.change(input, { target: { files: [f] } });
    await waitFor(() => expect(h.api.importEnhancementLUT).toHaveBeenCalledWith("Warm.cube", btoa("LUT_3D_SIZE 2\n")));
    await waitFor(() => expect((h.S.toast as ReturnType<typeof vi.fn>)).toHaveBeenCalledWith("Style “Warm” added"));
  });

  it("shows before/after previews from the loopback server: the sample scene, or the latest photo when the library has one", async () => {
    h.S = { ...h.S, boot: { mediaBase: "http://127.0.0.1:9", mediaToken: "tok" } };
    view.rerender(<SettingsPage />);
    const before = await screen.findByAltText("Original") as HTMLImageElement;
    expect(before.src).toContain("/enhance/preview?preset=original&intensity=1&w=480&src=sample&beauty=off&be=0");
    expect(before.src).toContain("&t=tok");
    cleanup();
    h.api.resolveEnhancementSource.mockResolvedValue({ id: "photo-7", kind: "photo" });
    view = render(<SettingsPage />);
    // "latest" is resolved once to a fixed media id; the preview never asks the server for "latest"
    await waitFor(() => expect((screen.getByAltText("Original") as HTMLImageElement).src).toContain("src=photo-7"));
    expect((screen.getByAltText("Original") as HTMLImageElement).src).not.toContain("src=latest");
    fireEvent.click(screen.getByRole("checkbox", { name: "Preview on the latest photo" }));
    expect((screen.getByAltText("Original") as HTMLImageElement).src).toContain("src=sample");
  });

  it("shows a failed style list and retries it instead of silently showing an empty list", async () => {
    h.api.enhancementPresets.mockReset().mockRejectedValueOnce(new Error("backend down")).mockResolvedValue(presets);
    cleanup();
    view = render(<SettingsPage />);
    expect((await screen.findByRole("alert")).textContent).toContain("The style list could not be loaded.");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect((screen.getByLabelText("Default style") as HTMLSelectElement).querySelectorAll("option").length).toBe(4));
    expect(screen.queryByText("The style list could not be loaded.")).toBeNull();
  });
});
