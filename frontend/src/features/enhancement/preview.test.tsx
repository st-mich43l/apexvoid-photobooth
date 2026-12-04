import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { BeautySettings } from "../../shared/types";

const h = vi.hoisted(() => ({ api: { resolveEnhancementSource: vi.fn(), skinEnhancementStatus: vi.fn() } }));
vi.mock("../../app/state", () => ({ useApp: () => ({ settings: { language: "en" }, boot: { mediaBase: "http://127.0.0.1:9", mediaToken: "tok" } }) }));
vi.mock("../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => e }));
import { BeforeAfter, PreviewImage } from "./PreviewImage";
import { beautyIsCustomized, beautyProfiles, usePreviewSource } from "./presets";

const natural: BeautySettings = { ...beautyProfiles.natural };
const params = (img: HTMLImageElement) => new URL(img.src).searchParams;

beforeEach(() => {
  h.api.resolveEnhancementSource.mockReset().mockResolvedValue({ id: "photo-1", kind: "photo" });
  h.api.skinEnhancementStatus.mockReset().mockResolvedValue({ state: "ready" });
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("BeforeAfter: the Original style and skin enhancement are independent", () => {
  it("Original + Natural: Before is untouched, After carries skin enhancement over the Original style", () => {
    render(<BeforeAfter preset="original" name="Original" intensity={1} source="photo-1" beauty={natural} />);
    const before = screen.getByAltText("Original") as HTMLImageElement; // the Before side
    const after = screen.getByAltText("With style") as HTMLImageElement;
    expect(params(before).get("be")).toBe("0");
    expect(params(before).get("preset")).toBe("original");
    expect(params(after).get("preset")).toBe("original");
    expect(params(after).get("be")).toBe("1");
    expect(params(after).get("beauty")).toBe("natural");
    expect(screen.getByText("Original + Natural")).toBeTruthy();
  });

  it("Original + Beauty off: both sides are the plain source", () => {
    render(<BeforeAfter preset="original" name="Original" intensity={1} source="sample" beauty={beautyProfiles.off} />);
    const imgs = screen.getAllByAltText("Original") as HTMLImageElement[];
    expect(imgs).toHaveLength(2);
    expect(imgs.map((i) => params(i).get("be"))).toEqual(["0", "0"]);
  });

  it("colour + Beauty off, colour + beauty, and zero-intensity colour + beauty each state exactly what they apply", () => {
    const { rerender } = render(<BeforeAfter preset="seoul-soft" name="Seoul Soft" intensity={0.8} source="photo-1" beauty={beautyProfiles.off} />);
    let after = screen.getByAltText("With style") as HTMLImageElement;
    expect([params(after).get("preset"), params(after).get("intensity"), params(after).get("be")]).toEqual(["seoul-soft", "0.8", "0"]);
    expect(screen.getByText("Seoul Soft · 80%")).toBeTruthy();
    rerender(<BeforeAfter preset="seoul-soft" name="Seoul Soft" intensity={0.8} source="photo-1" beauty={natural} />);
    after = screen.getByAltText("With style") as HTMLImageElement;
    expect([params(after).get("intensity"), params(after).get("be")]).toEqual(["0.8", "1"]);
    expect(screen.getByText("Seoul Soft · 80% + Natural")).toBeTruthy();
    rerender(<BeforeAfter preset="seoul-soft" name="Seoul Soft" intensity={0} source="photo-1" beauty={natural} />);
    after = screen.getByAltText("With style") as HTMLImageElement;
    expect([params(after).get("intensity"), params(after).get("be")]).toEqual(["0", "1"]);
    expect((screen.getAllByAltText("Original")[0] as HTMLImageElement).src).toContain("be=0"); // Before never changes
  });

  it("names a customized profile as customized", () => {
    render(<BeforeAfter preset="original" name="Original" intensity={1} source="photo-1" beauty={{ ...natural, smoothing: 0.6 }} />);
    expect(screen.getByText("Original + Natural (customized)")).toBeTruthy();
    expect(beautyIsCustomized(natural)).toBe(false);
    expect(beautyIsCustomized({ ...natural, smoothing: 0.6 })).toBe(true);
    expect(beautyIsCustomized({ ...natural, protectSkinColors: false })).toBe(true);
  });
});

describe("PreviewImage lifecycle", () => {
  it("an already-complete (cached) image is ready without any load event", () => {
    const proto = HTMLImageElement.prototype;
    const saved = ["complete", "naturalWidth", "naturalHeight"].map((k) => [k, Object.getOwnPropertyDescriptor(proto, k)] as const);
    Object.defineProperty(proto, "complete", { configurable: true, get: () => true });
    Object.defineProperty(proto, "naturalWidth", { configurable: true, get: () => 480 });
    Object.defineProperty(proto, "naturalHeight", { configurable: true, get: () => 320 });
    try {
      const { container } = render(<PreviewImage preset="seoul-soft" intensity={0.8} width={480} source="photo-1" alt="x" />);
      expect(container.querySelector(".enh-img")?.getAttribute("data-state")).toBe("ready");
      expect(screen.queryByRole("status")).toBeNull();
    } finally { for (const [k, d] of saved) { if (d) Object.defineProperty(proto, k, d); else delete (proto as unknown as Record<string, unknown>)[k]; } }
  });

  it("rapid slider updates end on the final URL; earlier ones leave no timers", () => {
    vi.useFakeTimers();
    const { container, rerender } = render(<PreviewImage preset="seoul-soft" intensity={0} width={480} source="photo-1" alt="x" />);
    for (let i = 1; i <= 20; i++) rerender(<PreviewImage preset="seoul-soft" intensity={i / 20} width={480} source="photo-1" alt="x" />);
    expect(params(container.querySelector("img")!).get("intensity")).toBe("1");
    expect(container.querySelector(".enh-img")?.getAttribute("data-state")).toBe("loading");
    Object.defineProperties(container.querySelector("img")!, { naturalWidth: { configurable: true, value: 480 }, naturalHeight: { configurable: true, value: 320 } });
    fireEvent.load(container.querySelector("img")!);
    expect(container.querySelector(".enh-img")?.getAttribute("data-state")).toBe("ready");
    expect(vi.getTimerCount()).toBe(0);
  });

  it("a preview of a photo that is gone says so; a beauty preview with an unavailable runtime says that", async () => {
    h.api.resolveEnhancementSource.mockRejectedValue(new Error("gone"));
    const gone = render(<PreviewImage preset="original" intensity={1} width={480} source="photo-9" alt="x" />);
    fireEvent.error(gone.container.querySelector("img")!);
    await waitFor(() => expect(gone.container.querySelector("img")!.getAttribute("src")).toContain("retry=1"));
    fireEvent.error(gone.container.querySelector("img")!);
    expect((await screen.findByRole("alert")).textContent).toContain("This photo is no longer available.");
    cleanup();
    h.api.resolveEnhancementSource.mockResolvedValue({ id: "photo-1", kind: "photo" });
    h.api.skinEnhancementStatus.mockResolvedValue({ state: "unavailable" });
    const down = render(<PreviewImage preset="original" intensity={1} width={480} source="photo-1" alt="x" beauty={natural} />);
    fireEvent.error(down.container.querySelector("img")!);
    await waitFor(() => expect(down.container.querySelector("img")!.getAttribute("src")).toContain("retry=1"));
    fireEvent.error(down.container.querySelector("img")!);
    expect((await screen.findByRole("alert")).textContent).toContain("Skin enhancement is unavailable");
  });

  it("a preview that times out reports the timeout and offers a retry that loads a fresh image", async () => {
    vi.useFakeTimers();
    const { container } = render(<PreviewImage preset="original" intensity={1} width={480} source="photo-1" alt="x" />);
    act(() => { vi.advanceTimersByTime(30_000); });
    act(() => { vi.advanceTimersByTime(600); });
    act(() => { vi.advanceTimersByTime(30_000); });
    expect(container.querySelector(".enh-img")?.getAttribute("data-state")).toBe("failed");
    await act(async () => { await Promise.resolve(); });
    expect(screen.getByRole("alert").textContent).toContain("The preview took too long.");
    const before = container.querySelector("img")!.getAttribute("src");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(container.querySelector("img")!.getAttribute("src")).not.toBe(before);
    expect(container.querySelector(".enh-img")?.getAttribute("data-state")).toBe("loading");
  });
});

describe("usePreviewSource pins the source", () => {
  it("resolves 'latest' once to a media id and keeps it when a newer photo exists", async () => {
    const { result } = renderHook(() => usePreviewSource());
    await waitFor(() => expect(result.current.source).toBe("photo-1"));
    expect(h.api.resolveEnhancementSource).toHaveBeenCalledTimes(1);
    expect(h.api.resolveEnhancementSource).toHaveBeenCalledWith("latest");
    h.api.resolveEnhancementSource.mockResolvedValue({ id: "photo-2", kind: "photo" });
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(result.current.source).toBe("photo-1"); // a newer capture never swaps it
    await act(async () => { result.current.setSource("latest"); });
    await waitFor(() => expect(result.current.source).toBe("photo-2")); // only an explicit request re-resolves
    act(() => { result.current.setSource("sample"); });
    expect(result.current.source).toBe("sample");
    act(() => { result.current.setSource("photo-77"); });
    expect(result.current.source).toBe("photo-77");
  });

  it("falls back to the sample scene when the library has no photo", async () => {
    h.api.resolveEnhancementSource.mockRejectedValue(new Error("none"));
    const { result } = renderHook(() => usePreviewSource());
    await waitFor(() => expect(result.current.resolving).toBe(false));
    expect(result.current).toMatchObject({ source: "sample", hasPhoto: false, isSample: true });
  });
});
