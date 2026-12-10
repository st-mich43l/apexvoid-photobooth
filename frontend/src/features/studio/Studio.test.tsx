import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({ S: {} as Record<string, unknown>, api: { boothReadiness: vi.fn() }, fullscreen: false }));
vi.mock("@wailsio/runtime", () => ({ Window: {
  IsFullscreen: vi.fn(async () => h.fullscreen),
  Fullscreen: vi.fn(async () => { h.fullscreen = true; }),
  UnFullscreen: vi.fn(async () => { h.fullscreen = false; }),
} }));
vi.mock("../../app/state", async () => {
  const { translate, formatTranslation } = await import("../../shared/i18n");
  return {
    useApp: () => h.S,
    useT: () => ({
      t: (key: Parameters<typeof translate>[1]) => translate((h.S.settings as { language?: string } | undefined)?.language, key),
      tf: (key: Parameters<typeof formatTranslation>[1], values: Record<string, string | number>) => formatTranslation((h.S.settings as { language?: string } | undefined)?.language, key, values),
    }),
  };
});
vi.mock("../../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => ({ message: String(e), action: "" }) }));
vi.mock("../camera/pages/CameraPage", () => ({ CameraPage: () => <div data-testid="page-CameraPage" /> }));
vi.mock("../dashboard/Dashboard", () => ({ Dashboard: () => <div data-testid="page-Dashboard" /> }));
vi.mock("../diagnostics/DiagnosticsPage", () => ({ DiagnosticsPage: () => <div data-testid="page-DiagnosticsPage" /> }));
vi.mock("../gallery/pages/Gallery", () => ({ Gallery: () => <div data-testid="page-Gallery" /> }));
vi.mock("../photo/PhotoPage", () => ({ PhotoPage: () => <div data-testid="page-PhotoPage" /> }));
vi.mock("../settings/pages/Settings", () => ({ SettingsPage: () => <div data-testid="page-SettingsPage" /> }));
vi.mock("../frames/pages/Frames", () => ({ Frames: () => <div data-testid="page-Frames" /> }));
vi.mock("../printer/pages/PrinterPage", () => ({ PrinterPage: () => <div data-testid="page-PrinterPage" /> }));
vi.mock("../video/VideoPage", () => ({ VideoPage: () => <div data-testid="page-VideoPage" /> }));
vi.mock("./operator/PreparePage", () => ({ PreparePage: () => <div data-testid="page-PreparePage" /> }));
vi.mock("../settings/MigrationDialog", () => ({ MigrationDialog: () => null }));
// stands for a page with unsaved work: it registers a guard that remembers where the operator wanted to go
const leaving = vi.hoisted(() => ({ wanted: [] as Array<() => void> }));
vi.mock("../enhancement/studio/EnhancementStudio", async () => {
  const { useEffect } = await import("react");
  return { EnhancementStudio: ({ leave }: { leave: { current: ((p: () => void) => void) | null } }) => {
    useEffect(() => { leave.current = (p) => { leaving.wanted.push(p); }; return () => { leave.current = null; }; }, [leave]);
    return <div data-testid="page-EnhancementStudio" />;
  } };
});
import { NAV_MAIN, NAV_TOOLS, Studio } from "./Studio";

// the project has no @types/node; the tests run in node, so read the stylesheet from disk
// @ts-ignore
const { readFileSync } = (await import("node:fs")) as { readFileSync: (p: string, e: string) => string };
const css = readFileSync(`${(globalThis as unknown as { process: { cwd(): string } }).process.cwd()}/src/features/studio/operator/operator.css`, "utf8");

beforeEach(() => {
  window.location.hash = "";
  h.fullscreen = false;
  h.api.boothReadiness.mockReset().mockResolvedValue({ canStart: true, items: [] });
  h.S = { settings: {}, camera: { device: { name: "C", simulated: false }, state: "connected", reconnecting: false }, boot: { version: "t" }, location: {}, refreshReadiness: vi.fn() };
});
afterEach(cleanup);

describe("Studio navigation", () => {
  it("daily operations first, everything else under Tools, and no page lost", () => {
    expect(NAV_MAIN.map(([id]) => id)).toEqual(["dashboard", "prepare", "camera", "printer", "frames", "enhance", "gallery"]);
    expect(NAV_TOOLS.map(([id]) => id)).toEqual(["photo", "video", "shooting", "settings", "diagnostics"]);
    render(<Studio onBooth={vi.fn()} />);
    const nav = screen.getByRole("navigation", { name: "Studio navigation" });
    expect(within(within(nav).getByRole("group", { name: "Daily" })).getAllByRole("button")).toHaveLength(7);
    expect(within(within(nav).getByRole("group", { name: "Tools" })).getAllByRole("button")).toHaveLength(5);
  });
  it("asks a page with unsaved work before leaving it, by navigation or by opening the booth", async () => {
    const onBooth = vi.fn();
    render(<Studio onBooth={onBooth} />);
    fireEvent.click(screen.getByRole("button", { name: "Enhance" }));
    fireEvent.click(screen.getByRole("button", { name: "Gallery" }));
    fireEvent.click(screen.getByRole("button", { name: "Open Booth Mode" }));
    expect(screen.getByTestId("page-EnhancementStudio")).toBeTruthy();
    expect(h.api.boothReadiness).not.toHaveBeenCalled();
    expect(leaving.wanted).toHaveLength(2);
    act(() => leaving.wanted[0]());
    expect(screen.getByTestId("page-Gallery")).toBeTruthy();
    leaving.wanted.length = 0;
  });
  it("marks the current page and opens each page without a reload", () => {
    render(<Studio onBooth={vi.fn()} />);
    expect(screen.getByRole("button", { name: "Dashboard" }).getAttribute("aria-current")).toBe("page");
    fireEvent.click(screen.getByRole("button", { name: "Prepare Booth" }));
    expect(screen.getByTestId("page-PreparePage")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Prepare Booth" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("button", { name: "Dashboard" }).getAttribute("aria-current")).toBeNull();
    for (const [id, test] of [["Camera", "CameraPage"], ["Printer", "PrinterPage"], ["Frames", "Frames"], ["Gallery", "Gallery"], ["Photo", "PhotoPage"], ["Video", "VideoPage"], ["Settings", "SettingsPage"], ["Diagnostics", "DiagnosticsPage"]]) {
      fireEvent.click(screen.getByRole("button", { name: id })); expect(screen.getByTestId(`page-${test}`)).toBeTruthy();
    }
  });
  it("deep links such as #prepare open that page", () => {
    window.location.hash = "#prepare";
    render(<Studio onBooth={vi.fn()} />);
    expect(screen.getByTestId("page-PreparePage")).toBeTruthy();
  });
  it("Open Booth Mode in the navigation checks readiness first and launches once, however often it is clicked", async () => {
    const onBooth = vi.fn();
    render(<Studio onBooth={onBooth} />);
    const b = screen.getByRole("button", { name: "Open Booth Mode" });
    fireEvent.click(b); fireEvent.click(b); fireEvent.click(b);
    await waitFor(() => expect(onBooth).toHaveBeenCalledTimes(1));
    expect(h.api.boothReadiness).toHaveBeenCalledTimes(1);
  });
  it("does not launch when a required check fails", async () => {
    const onBooth = vi.fn();
    h.api.boothReadiness.mockResolvedValue({ canStart: false, items: [{ key: "camera", label: "Photo camera", required: true, state: "problem", detail: "No camera is connected.", action: "Connect one." }] });
    render(<Studio onBooth={onBooth} />);
    fireEvent.click(screen.getByRole("button", { name: "Open Booth Mode" }));
    expect((await screen.findByRole("dialog")).textContent).toMatch(/No camera is connected/);
    expect(onBooth).not.toHaveBeenCalled();
  });
});

describe("Studio layouts", () => {
  it("keeps the booth action in the header and shows the actual version", () => {
    h.S.boot = { version: "0.2.0+abc1234" };
    render(<Studio onBooth={vi.fn()} />);
    expect(screen.getByText("v0.2.0+abc1234")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Open Booth Mode" }).closest("header")).toBeTruthy();
    expect(screen.getByRole("navigation").classList.contains("bottom-nav")).toBe(true);
  });
  it("enters and leaves fullscreen", async () => {
    render(<Studio onBooth={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "Enter fullscreen" }));
    await screen.findByRole("button", { name: "Exit fullscreen" });
    expect(h.fullscreen).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Exit fullscreen" }));
    await screen.findByRole("button", { name: "Enter fullscreen" });
    expect(h.fullscreen).toBe(false);
  });
  it("Prepare Booth is two columns on wide screens and one in portrait", () => {
    expect(css).toMatch(/\.prep-grid \{ display: grid; grid-template-columns: repeat\(2, minmax\(0, 1fr\)\)/);
    expect(css).toMatch(/@media \(orientation: portrait\) \{ \.prep-grid \{ grid-template-columns: 1fr/);
  });
  it("controls stay comfortable to touch", () => {
    expect(css).toMatch(/\.stepper button \{ min-width: 44px; min-height: 44px/);
  });
});
