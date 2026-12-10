import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { shootingArea } from "../../test/shootingFixtures";
import type { ShootingArea, SlotArea } from "../../shared/types";

const h = vi.hoisted(() => ({
  api: { listFrames: vi.fn(), inspectShootingArea: vi.fn(), shootingGridPreview: vi.fn(), calibrationGrid: vi.fn(), setCameraView: vi.fn(), startLiveView: vi.fn() },
  app: {} as Record<string, unknown>,
}));
vi.mock("../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => e }));
vi.mock("../../app/state", async () => {
  const { translate, formatTranslation } = await import("../../shared/i18n");
  return {
    useApp: () => h.app,
    useT: () => {
      const language = (h.app.settings as { language?: string }).language;
      return { t: (k: Parameters<typeof translate>[1]) => translate(language, k), tf: (k: Parameters<typeof formatTranslation>[1], v: Record<string, string | number>) => formatTranslation(language, k, v) };
    },
  };
});
vi.mock("../../shared/ui", async (orig) => ({ ...(await orig<typeof import("../../shared/ui")>()), LivePreview: () => <div data-testid="live" /> }));
import { ShootingAreaPage } from "./ShootingAreaPage";

const slot: SlotArea = { index: 0, photo: 0, widthIn: 1.7, heightIn: 1.2, window: { x: 0, y: 0, w: 510, h: 360 }, aspect: 1.4167, focusX: 0.5, focusY: 0.5, crop: { x: 54, y: 0, w: 1812, h: 1280 }, area: { x: 0.028, y: 0, w: 0.944, h: 1 } };
const answer = (o: Partial<ShootingArea> = {}, camera: Partial<ShootingArea["camera"]> = {}): ShootingArea => {
  const a = shootingArea();
  return { ...a, area: { ...a.area, slots: [slot] }, ...o, camera: { ...a.camera, ...camera } };
};
const frame = { id: "four", name: "Four", builtin: false };

beforeEach(() => {
  h.app = { camera: { device: { id: "c", name: "C" }, liveView: true }, settings: { language: "en", templateId: "" }, setSettings: vi.fn(), toast: vi.fn(), libraryVersion: 0 };
  for (const f of Object.values(h.api)) f.mockReset().mockResolvedValue(undefined);
  h.api.listFrames.mockResolvedValue({ frames: [frame] });
  h.api.inspectShootingArea.mockResolvedValue(answer());
  h.api.shootingGridPreview.mockResolvedValue("data:image/jpeg;base64,AA==");
});
afterEach(cleanup);

describe("Shooting Area inspector", () => {
  it("shows the frame, its windows and crops, the camera's two sizes and how far the mapping is verified", async () => {
    render(<ShootingAreaPage />);
    const slots = await screen.findByRole("region", { name: "Photo windows" });
    expect(within(slots).getByText("510 × 360")).toBeTruthy();
    expect(within(slots).getByText("1.4167")).toBeTruthy();
    expect(within(slots).getByText("2.8%, 0.0%, 94.4%, 100.0%")).toBeTruthy();
    expect(within(slots).getByText(/revision 1/)).toBeTruthy();
    const cam = screen.getByRole("region", { name: "Camera" });
    expect(within(cam).getByText("640 × 427 px")).toBeTruthy();
    expect(within(cam).getByText("1920 × 1280 px")).toBeTruthy();
    expect(within(cam).getByText(/says nothing about real hardware/)).toBeTruthy();
    expect(await screen.findByAltText("Calibration grid composed into the frame")).toBeTruthy();
    expect(screen.getByTestId("live")).toBeTruthy();
  });

  it("says in Vietnamese what is wrong when the mapping is unverified and the print would cut the picture", async () => {
    (h.app.settings as { language: string }).language = "vi";
    h.api.inspectShootingArea.mockResolvedValue(answer({ warnings: ["mapping_unverified", "print_fill_crops"] }, { mapping: "unverified", simulated: false }));
    render(<ShootingAreaPage />);
    expect(await screen.findByText(/Chưa ai kiểm tra/)).toBeTruthy();
    expect(screen.getByText(/Lấp đầy/)).toBeTruthy();
    expect(screen.getByText(/Chưa kiểm chứng/)).toBeTruthy();
  });

  it("saves a measured camera view as fractions, and refuses impossible figures", async () => {
    render(<ShootingAreaPage />);
    const form = await screen.findByRole("region", { name: "Camera calibration" });
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "90" } });
    const left = within(form).getByRole("spinbutton", { name: /Left edge/ });
    expect((left as HTMLInputElement).disabled).toBe(true);
    fireEvent.click(within(form).getByRole("checkbox"));
    fireEvent.change(left, { target: { value: "5" } });
    const width = within(form).getByRole("spinbutton", { name: /Width/ });
    fireEvent.change(width, { target: { value: "2" } });
    expect((within(form).getByRole("button", { name: "Save camera view" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(width, { target: { value: "90" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save camera view" }));
    await waitFor(() => expect(h.api.setCameraView).toHaveBeenCalledWith("c", { rotate: 90, calibrated: true, fovX: 0.05, fovY: 0, fovW: 0.9, fovH: 1 }));
    expect(h.app.setSettings).toHaveBeenCalled();
  });

  it("offers no calibration for a webcam, whose photo is a frame of the live stream", async () => {
    h.api.inspectShootingArea.mockResolvedValue(answer({}, { mapping: "same_stream", adjustable: false }));
    render(<ShootingAreaPage />);
    await screen.findByRole("region", { name: "Camera" });
    expect(screen.queryByRole("region", { name: "Camera calibration" })).toBeNull();
  });
});
