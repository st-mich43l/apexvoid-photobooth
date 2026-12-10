import { StrictMode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render } from "@testing-library/react";

const S = vi.hoisted(() => ({ url: "http://x/preview?n=1", liveView: true }));
vi.mock("../app/state", () => ({
  useApp: () => ({ camera: { liveView: S.liveView, state: S.liveView ? "liveview" : "connected", reconnecting: false, device: { name: "c" } }, previewUrl: S.url, settings: { previewMirror: false } }),
}));
import { LivePreview } from "./ui";

afterEach(() => { cleanup(); S.url = "http://x/preview?n=1"; S.liveView = true; });

// A stream left on a removed element stays open; six of them block every photograph the app serves.
describe("a camera stream is closed when its picture goes away", () => {
  const view = () => render(<StrictMode><LivePreview /></StrictMode>);

  it("opens the stream, and takes the address off when the screen is left", () => {
    const { container, unmount } = view();
    const img = container.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("http://x/preview?n=1");
    unmount();
    expect(img.hasAttribute("src")).toBe(false);
  });

  it("closes the old stream when the address changes or the live view stops", () => {
    const { container, rerender } = view();
    const first = container.querySelector("img")!;
    S.url = "http://x/preview?n=2";
    rerender(<StrictMode><LivePreview /></StrictMode>);
    const second = container.querySelector("img")!;
    expect(first.hasAttribute("src")).toBe(false);
    expect(second.getAttribute("src")).toBe("http://x/preview?n=2");
    S.liveView = false;
    rerender(<StrictMode><LivePreview /></StrictMode>);
    expect(container.querySelector("img")).toBeNull();
    expect(second.hasAttribute("src")).toBe(false);
  });
});
