import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { FaceStatus } from "../../shared/types";

const h = vi.hoisted(() => ({
  language: "en",
  camera: { liveView: true, state: "liveview", device: { name: "c" } } as Record<string, unknown>,
  api: { facialStatus: vi.fn(), startLiveView: vi.fn(), patchSettings: vi.fn() },
}));
vi.mock("../../app/state", async () => {
  const { translate } = await import("../../shared/i18n");
  return {
    useApp: () => ({ camera: h.camera, facesUrl: "http://x/faces.mjpg?t=k" }),
    useT: () => ({ t: (k: Parameters<typeof translate>[1]) => translate(h.language, k) }),
  };
});
vi.mock("../../shared/api", () => ({ api: h.api }));

import { FacialAnalysis } from "./FacialAnalysis";

const status = (over: Partial<FaceStatus> = {}): FaceStatus => ({
  state: "running", detected: 2, tracked: 2, masked: 1, detectHz: 6.04, segmentHz: 2.96, detectP50: 9, detectP95: 14, segmentP50: 71, segmentP95: 90, followP50: 1.62, followP95: 3.4,
  lost: 3, recovered: 2, cuts: 1, stale: 4, errors: 0,
  tracks: [{ track: 1, state: "tracked", confidence: 0.93, maskAgeMs: 180 }, { track: 2, state: "tracked", confidence: 0.7, maskAgeMs: -1, hold: "overlap" }],
  ...over,
});
const image = () => document.querySelector("img");
const openAndEnable = async () => {
  fireEvent.click(screen.getByRole("button", { expanded: false }));
  fireEvent.click(screen.getAllByRole("checkbox")[0]);
  await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  vi.clearAllMocks();
  h.language = "en";
  h.camera = { liveView: true, state: "liveview", device: { name: "c" } };
  h.api.facialStatus.mockResolvedValue(status());
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("experimental facial analysis", () => {
  it("is closed by default and analyses nothing until switched on", () => {
    render(<FacialAnalysis />);
    expect(screen.queryByRole("checkbox")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Experimental facial analysis" }));
    expect(screen.getByRole("checkbox", { name: "Analyse faces now" })).toHaveProperty("checked", false);
    expect(image()).toBeNull();
    expect(h.api.facialStatus).not.toHaveBeenCalled();
    expect(screen.getByText(/Nothing is retouched\. Guests never see this/)).toBeTruthy();
  });

  it("asks for the layers chosen and shows the counts and each temporary track", async () => {
    render(<FacialAnalysis />);
    await openAndEnable();
    expect(image()?.getAttribute("src")).toBe("http://x/faces.mjpg?t=k&boxes=1&marks=1&tracks=1&skin=1&a=0");
    fireEvent.click(screen.getByRole("checkbox", { name: "Protected features" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Landmarks" }));
    expect(image()?.getAttribute("src")).toBe("http://x/faces.mjpg?t=k&boxes=1&tracks=1&skin=1&protected=1&a=0");
    const text = document.querySelector(".live-diagnostics")!.textContent!;
    expect(text).toContain("6.0 / 3.0 Hz");
    expect(text).toContain("p50 71 ms · p95 90 ms");
    expect(text).toContain("3 / 2 / 1");
    expect(screen.getByRole("row", { name: "1 Followed 93% 180 ms" })).toBeTruthy();
    expect(screen.getByRole("row", { name: "2 Followed 70% Faces overlap" })).toBeTruthy();
  });

  it("closes the connection, and so the analysis, when switched off", async () => {
    render(<FacialAnalysis />);
    await openAndEnable();
    const el = image()!;
    fireEvent.click(screen.getByRole("checkbox", { name: "Analyse faces now" }));
    expect(el.getAttribute("src")).toBeNull();
    expect(image()).toBeNull();
  });

  it("opens the view again after an error, and says when the models are missing (both languages)", async () => {
    vi.useFakeTimers();
    render(<FacialAnalysis />);
    await openAndEnable();
    fireEvent.error(image()!);
    act(() => { vi.advanceTimersByTime(1000); });
    expect(image()?.getAttribute("src")).toContain("&a=1");
    cleanup();
    vi.useRealTimers();
    for (const [language, text] of [["en", /not available on this PC/], ["vi", /không có mô hình khuôn mặt/]] as const) {
      h.language = language;
      h.api.facialStatus.mockResolvedValue(status({ state: "unavailable", tracks: [] }));
      render(<FacialAnalysis />);
      await openAndEnable();
      expect(await screen.findByText(text)).toBeTruthy();
      cleanup();
    }
  });

  it("does not open a stream without a live camera, and offers to start it", async () => {
    h.camera = { liveView: false, state: "connected", device: { name: "c" } };
    h.api.startLiveView.mockResolvedValue(undefined);
    render(<FacialAnalysis />);
    await openAndEnable();
    expect(image()).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Start the camera preview" }));
    expect(h.api.startLiveView).toHaveBeenCalled();
  });
});
