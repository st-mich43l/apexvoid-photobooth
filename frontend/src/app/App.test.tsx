import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({ api: { enterBooth: vi.fn() }, boot: { booth: false }, toast: vi.fn() }));
vi.mock("../shared/api", () => ({ api: h.api, toAppError: (e: unknown) => (e instanceof Error ? e : new Error(String(e))) }));
vi.mock("./state", () => ({ useApp: () => ({ boot: h.boot, toast: h.toast }) }));
vi.mock("../features/booth/Booth", () => ({ Booth: () => <p>guest screen</p> }));
vi.mock("../features/studio/Studio", () => ({ Studio: ({ onBooth }: { onBooth: () => void }) => <button onClick={onBooth}>Start Booth</button> }));
import App from "./App";

beforeEach(() => { h.api.enterBooth.mockReset().mockResolvedValue(undefined); h.toast.mockReset(); h.boot.booth = false; window.location.hash = ""; });
afterEach(cleanup);

describe("Booth Mode is held by the backend", () => {
  it("restricts the backend before showing the guest screen", async () => {
    let allow!: () => void;
    h.api.enterBooth.mockReturnValueOnce(new Promise<void>((r) => { allow = r; }));
    render(<App />);
    fireEvent.click(screen.getByRole("button", { name: "Start Booth" }));
    expect(screen.queryByText("guest screen")).toBeNull();
    allow();
    await screen.findByText("guest screen");
  });

  it("stays in Studio when the backend cannot be restricted", async () => {
    h.api.enterBooth.mockRejectedValueOnce(new Error("bridge down"));
    render(<App />);
    fireEvent.click(screen.getByRole("button", { name: "Start Booth" }));
    await waitFor(() => expect(h.toast).toHaveBeenCalledWith("bridge down", "err"));
    expect(screen.queryByText("guest screen")).toBeNull();
  });

  it("returns to the guest screen after a reload, whatever the address says", () => {
    h.boot.booth = true;
    render(<App />);
    expect(screen.getByText("guest screen")).toBeTruthy();
  });

  it("restricts a #booth deep link", () => {
    window.location.hash = "#booth";
    render(<App />);
    expect(h.api.enterBooth).toHaveBeenCalledTimes(1);
  });
});
