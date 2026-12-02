import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, act } from "@testing-library/react";
import { MediaImage } from "./MediaImage";

afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("MediaImage", () => {
  it("reports ready only after a decoded image has nonzero dimensions", () => {
    const status = vi.fn();
    const { container } = render(<MediaImage src="/photo" alt="photo" onStatus={status} />);
    const image = container.querySelector("img")!;
    Object.defineProperties(image, { naturalWidth: { configurable: true, value: 1600 }, naturalHeight: { configurable: true, value: 1200 } });
    fireEvent.load(image);
    expect(container.querySelector(".media-image")?.getAttribute("data-state")).toBe("ready");
    expect(status).toHaveBeenLastCalledWith(true);
  });

  it("retries failed requests twice, then exposes a manual retry", () => {
    vi.useFakeTimers();
    const { container } = render(<MediaImage src="/photo" alt="photo" />);
    fireEvent.error(container.querySelector("img")!);
    act(() => { vi.advanceTimersByTime(500); });
    expect(container.querySelector("img")?.getAttribute("src")).toContain("retry=1");
    fireEvent.error(container.querySelector("img")!);
    act(() => { vi.advanceTimersByTime(1400); });
    expect(container.querySelector("img")?.getAttribute("src")).toContain("retry=2");
    fireEvent.error(container.querySelector("img")!);
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(container.querySelector("img")?.getAttribute("src")).toContain("retry=3");
  });

  it("cancels a pending request timeout when unmounted", () => {
    vi.useFakeTimers();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { unmount } = render(<MediaImage src="/pending" alt="photo" />);
    unmount();
    act(() => { vi.advanceTimersByTime(11000); });
    expect(warn).not.toHaveBeenCalled();
    warn.mockRestore();
  });

  // A cached or very fast image can finish before the component's effects run; no load event follows, so it must be
  // recognised from the element itself (this used to leave thumbnails on "Loading…" until the 10 s timeout).
  describe("an image that is already loaded when it is mounted", () => {
    const proto = HTMLImageElement.prototype;
    const original = { complete: Object.getOwnPropertyDescriptor(proto, "complete"), naturalWidth: Object.getOwnPropertyDescriptor(proto, "naturalWidth"), naturalHeight: Object.getOwnPropertyDescriptor(proto, "naturalHeight") };
    const loaded = (w: number, h: number) => {
      Object.defineProperty(proto, "complete", { configurable: true, get: () => true });
      Object.defineProperty(proto, "naturalWidth", { configurable: true, get: () => w });
      Object.defineProperty(proto, "naturalHeight", { configurable: true, get: () => h });
    };
    afterEach(() => { for (const [k, d] of Object.entries(original)) { if (d) Object.defineProperty(proto, k, d); else delete (proto as unknown as Record<string, unknown>)[k]; } });

    it("is ready at once, reports its size, and never shows the loading message", () => {
      loaded(1600, 1067);
      const status = vi.fn(), decoded = vi.fn();
      const { container } = render(<MediaImage src="/cached" alt="photo" onStatus={status} onDecoded={decoded} />);
      expect(container.querySelector(".media-image")?.getAttribute("data-state")).toBe("ready");
      expect(container.querySelector(".media-image-message")).toBeNull();
      expect(status).toHaveBeenLastCalledWith(true);
      expect(decoded).toHaveBeenCalledWith(1600, 1067);
    });

    it("is ready again when its source changes to another cached image", () => {
      loaded(800, 600);
      const { container, rerender } = render(<MediaImage src="/a" alt="photo" />);
      rerender(<MediaImage src="/b" alt="photo" />);
      expect(container.querySelector(".media-image")?.getAttribute("data-state")).toBe("ready");
    });

    it("an image that is complete but has no dimensions is not accepted", () => {
      loaded(0, 0);
      const { container } = render(<MediaImage src="/broken" alt="photo" />);
      expect(container.querySelector(".media-image")?.getAttribute("data-state")).toBe("loading");
    });
  });
});
