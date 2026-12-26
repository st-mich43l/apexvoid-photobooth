import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { EnhancementPreset, Settings } from "../../shared/types";

const h = vi.hoisted(() => ({
  S: {} as Record<string, unknown>,
  api: { patchSettings: vi.fn(), enhancementPresets: vi.fn(), listMedia: vi.fn(), getMedia: vi.fn(), skinEnhancementStatus: vi.fn() },
}));
vi.mock("../../app/state", async () => {
  const { translate, formatTranslation } = await import("../../shared/i18n");
  return { useApp: () => h.S, useT: () => ({ t: (k: Parameters<typeof translate>[1]) => translate("en", k), tf: (k: Parameters<typeof translate>[1], v: Record<string, string | number>) => formatTranslation("en", k, v) }) };
});
vi.mock("../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => Object.assign(new Error(String(e)), { action: "" }) }));
import { EnhancementPanel } from "./EnhancementPanel";
import { AppliedStyle, PlannedStyleChip } from "./StyleChips";
import { activeStyle, appliedRecord, beautyProfiles, enhancementOf } from "./presets";

const builtin = (id: string, nameKey: string, def = 0.8): EnhancementPreset => ({ id, version: 1, nameKey, descriptionKey: nameKey + "Desc", category: "portrait", builtin: true, defaultIntensity: def, colorProfile: "srgb" });
const presets: EnhancementPreset[] = [
  builtin("original", "enhPresetOriginal", 1), builtin("seoul-soft", "enhPresetSeoulSoft"), builtin("noir-glam", "enhPresetNoirGlam", 1),
  { id: "lut-abc", version: 1, name: "My Film", category: "custom", builtin: false, defaultIntensity: 1, colorProfile: "srgb", lut: { sha256: "a".repeat(64), amount: 1 } },
];
const settings = (e?: Partial<Settings["enhancement"]>): Settings => ({ language: "en", enhancement: e ? { enabled: false, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, ...e } : undefined } as unknown as Settings);

beforeEach(() => {
  h.S = { settings: settings({ enabled: true }), setSettings: vi.fn(), toast: vi.fn(), boot: { mediaBase: "http://127.0.0.1:9", mediaToken: "tok" } };
  h.api.enhancementPresets.mockReset().mockResolvedValue(presets);
  h.api.skinEnhancementStatus.mockReset().mockResolvedValue({ state: "ready", version: "pe2.4" });
  h.api.listMedia.mockReset().mockResolvedValue([]);
  h.api.getMedia.mockReset();
  h.api.patchSettings.mockReset().mockImplementation(async (p: Partial<Settings>) => ({ restartRequired: false, settings: { ...(h.S.settings as Settings), ...p } }));
});
afterEach(cleanup);

describe("enhancement helpers", () => {
  it("fills missing settings and resolves the active style against the list", () => {
    expect(enhancementOf(null)).toEqual({ enabled: false, defaultPresetId: "seoul-soft", defaultIntensity: 0.8, beauty: { enabled: false, profile: "off", protectSkinColors: false, smoothing: 0, toneBalance: 0, illumination: 0, texturePreservation: 0, rednessCorrection: 0 }, guest: { mode: "operator_locked", looks: [], defaultLookId: "", allowOriginal: true, showEnhancedThumbnails: true, requirePreviews: false }, live: { enabled: false, mode: "color", quality: "balanced", adaptiveQuality: true, beauty: { allowInBooth: false, maxFaces: 2 } } });
    expect(activeStyle(settings({ enabled: true }), presets, true)).toMatchObject({ enabled: true, unavailable: false, grading: true, percent: 80 });
    expect(activeStyle(settings({ enabled: true, defaultPresetId: "gone" }), presets, true)).toMatchObject({ unavailable: true, grading: false });
    expect(activeStyle(settings({ enabled: true, defaultPresetId: "gone" }), [], false).unavailable).toBe(false); // an unloaded list never claims a style is gone
    expect(activeStyle(settings({ enabled: true, defaultPresetId: "original" }), presets, true).grading).toBe(false);
    expect(activeStyle(settings({ enabled: false }), presets, true).grading).toBe(false);
  });
  it("reads the applied record of a composed image and ignores garbage", () => {
    expect(appliedRecord({ enhancement: "" })).toBeNull();
    expect(appliedRecord({ enhancement: "{oops" })).toBeNull();
    expect(appliedRecord({ enhancement: '{"applied":true,"presetId":"seoul-soft","intensity":0.8}' })).toMatchObject({ applied: true, presetId: "seoul-soft", intensity: 0.8 });
  });
});

describe("Studio panel", () => {
  it("shows whether enhancement is on, the active style and its intensity", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    const card = screen.getByRole("region", { name: "Photo enhancement" });
    await within(card).findByText("Seoul Soft · 80%", { selector: "strong" });
    expect(within(card).getByRole("switch", { name: /Enhance the photos of new sessions/ })).toHaveProperty("checked", true);
    expect(within(card).getByText("On")).toBeTruthy();
    expect(card.getAttribute("data-view")).toBe("ready");
  });

  it("says plainly when it is off and saves the switch through PatchSettings", async () => {
    h.S.settings = settings();
    render(<EnhancementPanel go={vi.fn()} />);
    const card = screen.getByRole("region", { name: "Photo enhancement" });
    expect(within(card).getByText("Off: photos are used exactly as captured.")).toBeTruthy();
    expect(card.getAttribute("data-view")).toBe("info");
    fireEvent.click(within(card).getByRole("switch"));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { enabled: true } }));
  });

  it("sends only the field that changed, so quick successive changes cannot undo each other", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    fireEvent.click(await screen.findByRole("button", { name: "Choose style…" }));
    fireEvent.click(await screen.findByRole("radio", { name: /Noir Glam/ }));
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { defaultPresetId: "noir-glam" } }));
    expect(Object.keys((h.api.patchSettings.mock.calls[0][0] as { enhancement: object }).enhancement)).toEqual(["defaultPresetId"]);
  });

  it("saves the intensity when the slider is released, not on every step", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    const slider = await screen.findByRole("slider", { name: "Intensity" });
    fireEvent.change(slider, { target: { value: "55" } });
    fireEvent.change(slider, { target: { value: "60" } });
    expect(h.api.patchSettings).not.toHaveBeenCalled();
    fireEvent.keyUp(slider);
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledTimes(1));
    expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { defaultIntensity: 0.6 } });
  });

  it("chooses a style visually: every built-in and custom style is a tile, selection is saved", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    fireEvent.click(await screen.findByRole("button", { name: "Choose style…" }));
    const dialog = screen.getByRole("dialog", { name: "Choose a photo style" });
    const tiles = await within(dialog).findAllByRole("radio");
    expect(tiles.map((t) => t.textContent?.replace("Selected", ""))).toEqual(["Original", "Seoul Soft", "Noir Glam", "My Film"]);
    expect(tiles[1].getAttribute("aria-checked")).toBe("true");
    // every tile previews the same photo through the real renderer, each with its own style
    const urls = [...dialog.querySelectorAll(".enh-tile img")].map((i) => (i as HTMLImageElement).src);
    expect(urls.map((u) => new URL(u).searchParams.get("preset"))).toEqual(["original", "seoul-soft", "noir-glam", "lut-abc"]);
    expect(new Set(urls.map((u) => new URL(u).searchParams.get("src"))).size).toBe(1);
    fireEvent.click(tiles[2]);
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { defaultPresetId: "noir-glam" } }));
  });

  it("links to the advanced settings", async () => {
    const go = vi.fn();
    render(<EnhancementPanel go={go} />);
    fireEvent.click(await screen.findByRole("button", { name: "Advanced settings" }));
    expect(go).toHaveBeenCalledWith("settings");
  });

  it("warns when the saved style no longer exists", async () => {
    h.S.settings = settings({ enabled: true, defaultPresetId: "deleted" });
    render(<EnhancementPanel go={vi.fn()} />);
    const card = screen.getByRole("region", { name: "Photo enhancement" });
    await within(card).findByText("This style is no longer available. New sessions will use Original.");
    expect(card.getAttribute("data-view")).toBe("warning");
  });

  it("shows a failed style list with a retry that recovers", async () => {
    h.api.enhancementPresets.mockReset().mockRejectedValueOnce(new Error("backend down")).mockResolvedValue(presets);
    render(<EnhancementPanel go={vi.fn()} />);
    const card = screen.getByRole("region", { name: "Photo enhancement" });
    expect((await within(card).findByRole("alert")).textContent).toContain("The style list could not be loaded.");
    expect(card.getAttribute("data-view")).toBe("warning");
    fireEvent.click(within(card).getByRole("button", { name: "Try again" }));
    await within(card).findByText("Seoul Soft · 80%", { selector: "strong" });
    expect(within(card).queryByRole("alert")).toBeNull();
  });

  it("shows a failed preview with a retry that loads a fresh image", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    const after = await screen.findByAltText("With style");
    fireEvent.error(after); // one automatic retry first …
    await waitFor(() => expect((screen.getByAltText("With style") as HTMLImageElement).src).toContain("&retry=1"));
    fireEvent.error(screen.getByAltText("With style")); // … then the failure is shown with a manual retry
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("The preview could not be made.");
    const before = (screen.getByAltText("With style") as HTMLImageElement).src;
    fireEvent.click(within(alert).getByRole("button", { name: "Try again" }));
    await waitFor(() => expect((screen.getByAltText("With style") as HTMLImageElement).src).not.toBe(before));
    expect((screen.getByAltText("With style") as HTMLImageElement).src).toContain("&r=1");
  });

  it("reports a save failure instead of swallowing it", async () => {
    h.api.patchSettings.mockRejectedValue(new Error("disk full"));
    render(<EnhancementPanel go={vi.fn()} />);
    fireEvent.click(await screen.findByRole("switch"));
    expect((await screen.findAllByRole("alert")).some((a) => /disk full/.test(a.textContent ?? ""))).toBe(true);
  });
});

describe("Studio panel: skin enhancement state", () => {
  const withBeauty = (beauty: Record<string, unknown>, e?: Partial<Settings["enhancement"]>) => settings({ enabled: false, beauty: beauty as never, ...e });
  const profile = () => screen.getByRole("combobox", { name: "Beauty profile" }) as HTMLSelectElement;
  const optionOf = (v: string) => Array.from(profile().options).find((o) => o.value === v)!;

  it("beauty-only is reported as active even while colour grading is off", async () => {
    h.S.settings = withBeauty({ ...beautyProfiles.natural });
    render(<EnhancementPanel go={vi.fn()} />);
    const card = screen.getByRole("region", { name: "Photo enhancement" });
    await within(card).findByText("Skin enhancement: Natural", { selector: "strong" });
    expect(within(card).getByText("On")).toBeTruthy();
    expect(within(card).queryByText(/Photos are used as captured/i)).toBeNull();
    expect(card.getAttribute("data-view")).toBe("ready");
    expect(activeStyle(h.S.settings as Settings, presets, true)).toMatchObject({ enabled: false, grading: false, active: true, beauty: { enabled: true, profile: "natural", customized: false } });
  });

  it("colour and beauty states are independent and are both listed when both are on", async () => {
    h.S.settings = withBeauty({ ...beautyProfiles.soft }, { enabled: true });
    render(<EnhancementPanel go={vi.fn()} />);
    await screen.findByText("Seoul Soft · 80% + Skin enhancement: Soft", { selector: "strong" });
  });

  it("a profile whose sliders were moved is shown as customized", async () => {
    h.S.settings = withBeauty({ ...beautyProfiles.natural, smoothing: 0.6 });
    render(<EnhancementPanel go={vi.fn()} />);
    await screen.findByText("Skin enhancement: Natural (customized)", { selector: "strong" });
    expect(profile().value).toBe("custom");
    expect(optionOf("custom").textContent).toBe("Natural (customized)");
  });

  it("an unavailable runtime is visible and recoverable, and beauty can still be switched off", async () => {
    h.api.skinEnhancementStatus.mockReset().mockResolvedValueOnce({ state: "unavailable", message: "no runtime" }).mockResolvedValue({ state: "ready" });
    h.S.settings = withBeauty({ ...beautyProfiles.natural });
    render(<EnhancementPanel go={vi.fn()} />);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Skin enhancement is on but unavailable");
    expect(profile().disabled).toBe(false);
    expect(optionOf("off").disabled).toBe(false);
    expect(optionOf("soft").disabled).toBe(true); // cannot be turned on while unavailable
    expect(screen.getByRole("region", { name: "Photo enhancement" }).getAttribute("data-view")).toBe("warning");
    fireEvent.change(profile(), { target: { value: "off" } });
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { beauty: beautyProfiles.off } }));
    // re-check: the status is asked again and the options are enabled once ready
    fireEvent.click(within(alert).getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(optionOf("soft").disabled).toBe(false));
    expect(h.api.skinEnhancementStatus).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("a status check that fails is shown with a retry, not a dead control", async () => {
    h.api.skinEnhancementStatus.mockReset().mockRejectedValueOnce(new Error("boom")).mockResolvedValue({ state: "ready" });
    render(<EnhancementPanel go={vi.fn()} />);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("Skin enhancement could not be checked.");
    expect(optionOf("off").disabled).toBe(false);
    fireEvent.click(within(alert).getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });

  it("choosing a profile sends the whole profile once through the patch path", async () => {
    render(<EnhancementPanel go={vi.fn()} />);
    await waitFor(() => expect(optionOf("studio").disabled).toBe(false));
    fireEvent.change(profile(), { target: { value: "studio" } });
    await waitFor(() => expect(h.api.patchSettings).toHaveBeenCalledTimes(1));
    expect(h.api.patchSettings).toHaveBeenCalledWith({ enhancement: { beauty: beautyProfiles.studio } });
  });
});

describe("Booth style chips", () => {
  it("before a session: names the style new sessions will use, or says Original", async () => {
    const { unmount } = render(<PlannedStyleChip language="en" />);
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Photo style: Seoul Soft · 80%"));
    unmount();
    h.S.settings = settings({ enabled: false });
    render(<PlannedStyleChip language="en" />);
    expect(screen.getByRole("status").textContent).toBe("Photo style: Original");
  });

  it("is localized for the guest language", async () => {
    render(<PlannedStyleChip language="vi" />);
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Phong cách ảnh: Seoul Soft · 80%"));
  });

  it("result screen: shows the style that was actually applied, from the persisted record", async () => {
    h.api.getMedia.mockResolvedValue({ id: "M1", enhancement: '{"applied":true,"presetId":"noir-glam","presetVersion":1,"intensity":1}' });
    render(<AppliedStyle mediaId="M1" language="en" />);
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Style: Noir Glam · 100%"));
  });

  it("result screen: a guest who chose a look sees the style without the operator's intensity", async () => {
    h.api.getMedia.mockResolvedValue({ id: "M1", enhancement: '{"applied":true,"presetId":"noir-glam","presetVersion":1,"intensity":0.9}' });
    render(<AppliedStyle mediaId="M1" language="en" forGuest />);
    await waitFor(() => expect(screen.getByRole("status").textContent).toBe("Style: Noir Glam"));
  });

  it("result screen: a fallback is reported as a fallback, never as the requested style", async () => {
    h.api.getMedia.mockResolvedValue({ id: "M1", enhancement: '{"applied":false,"presetId":"seoul-soft","intensity":0.8,"fallback":"lut_unavailable"}' });
    render(<AppliedStyle mediaId="M1" language="en" />);
    const chip = await screen.findByText("Original photos: the style could not be applied");
    expect(chip.textContent).not.toContain("Seoul");
    expect(chip.getAttribute("title")).toBe("Reason: lut_unavailable");
  });

  it("result screen: claims nothing when the image has no enhancement record or it cannot be read", async () => {
    h.api.getMedia.mockResolvedValue({ id: "M1", enhancement: "" });
    const { container, rerender } = render(<AppliedStyle mediaId="M1" language="en" />);
    await waitFor(() => expect(h.api.getMedia).toHaveBeenCalled());
    expect(container.textContent).toBe("");
    h.api.getMedia.mockRejectedValue(new Error("gone"));
    rerender(<AppliedStyle mediaId="M2" language="en" />);
    await waitFor(() => expect(h.api.getMedia).toHaveBeenCalledWith("M2"));
    expect(container.textContent).toBe("");
  });
});
