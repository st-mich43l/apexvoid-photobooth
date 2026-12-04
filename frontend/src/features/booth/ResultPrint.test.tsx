import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({ api: { printResult: vi.fn() }, S: {} as Record<string, unknown> }));
vi.mock("../../app/state", () => ({ useApp: () => h.S }));
vi.mock("../../shared/api", () => ({ api: h.api }));
vi.mock("../printer/PrintPanel", () => ({ PrintPanel: () => null }));
import { ResultPrint } from "./ResultPrint";

beforeEach(() => { h.S = { settings: { printerName: "Lab", language: "en" } }; h.api.printResult.mockReset(); });
afterEach(cleanup);

// PR #79: a definite print failure must not tell the guest a job may already be
// printing; only a spooler submission whose outcome is genuinely unknown may.
const tap = () => fireEvent.click(screen.getByRole("button", { name: "Print" }));
const doubleTap = () => { const button = screen.getByRole("button", { name: "Print" }); fireEvent.click(button); fireEvent.click(button); };
const UNKNOWN = "print submission status is unknown; check the Windows queue and printer before printing again";

describe("booth print result", () => {
  it("sends one job for a double tap and then asks for the operator for another copy", async () => {
    h.api.printResult.mockResolvedValue({ status: "queued" });
    render(<ResultPrint mediaId="r1" booth />);
    doubleTap();
    await screen.findByText(/Sent to the printer/);
    expect(h.api.printResult).toHaveBeenCalledTimes(1);
    expect(screen.getByText(/ask the operator/i)).toBeTruthy();
    expect((screen.getByRole("button", { name: /Sent to printer/ }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("reuses one request id for the tap, so the backend can refuse a duplicate", async () => {
    h.api.printResult.mockResolvedValue({ status: "queued" });
    render(<ResultPrint mediaId="r1" booth />);
    tap();
    await screen.findByText(/Sent to the printer/);
    expect(h.api.printResult.mock.calls[0][0]).toBe("r1");
    expect(typeof h.api.printResult.mock.calls[0][1]).toBe("string");
    expect(h.api.printResult.mock.calls[0][1].length).toBeGreaterThan(0);
  });

  it("a validation or setup error is a definite failure and keeps its detail", async () => {
    h.api.printResult.mockRejectedValue(new Error("The saved paper does not fit this frame."));
    render(<ResultPrint mediaId="r1" booth />);
    tap();
    const message = await screen.findByText(/The printer needs attention/);
    expect(message.textContent).toContain("The saved paper does not fit this frame.");
    expect(message.textContent).not.toMatch(/unknown/i);
    expect(screen.getByRole("button", { name: "Ask the operator" })).toBeTruthy();
  });

  it("an error without detail is still a definite failure", async () => {
    h.api.printResult.mockRejectedValue("offline");
    render(<ResultPrint mediaId="r1" booth />);
    tap();
    expect((await screen.findByText(/The printer needs attention/)).textContent).not.toMatch(/unknown/i);
  });

  it("a job the backend marked failed is a definite failure", async () => {
    h.api.printResult.mockResolvedValue({ status: "failed" });
    render(<ResultPrint mediaId="r1" booth />);
    tap();
    expect((await screen.findByText(/The printer needs attention/)).textContent).not.toMatch(/unknown/i);
  });

  it("an uncertain spooler outcome is reported as unknown and never invites a blind retry", async () => {
    h.api.printResult.mockRejectedValue(new Error(UNKNOWN));
    render(<ResultPrint mediaId="r1" booth />);
    tap();
    await screen.findByText(/Submission status unknown/);
    expect((screen.getByRole("button", { name: "Ask the operator" }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Ask the operator" }));
    await waitFor(() => expect(h.api.printResult).toHaveBeenCalledTimes(1));
  });

  it("shows no print button when the operator has not set up a printer", () => {
    h.S = { settings: { printerName: "", language: "en" } };
    const { container } = render(<ResultPrint mediaId="r1" booth />);
    expect(container.querySelector("button")).toBeNull();
  });

  it("a new result starts fresh: its own request id and an enabled button", async () => {
    h.api.printResult.mockResolvedValue({ status: "queued" });
    const { rerender } = render(<ResultPrint mediaId="r1" booth />);
    tap();
    await screen.findByText(/Sent to the printer/);
    rerender(<ResultPrint mediaId="r2" booth />);
    await waitFor(() => expect((screen.getByRole("button", { name: "Print" }) as HTMLButtonElement).disabled).toBe(false));
    tap();
    await waitFor(() => expect(h.api.printResult).toHaveBeenCalledTimes(2));
    expect(h.api.printResult.mock.calls[1][0]).toBe("r2");
    expect(h.api.printResult.mock.calls[1][1]).not.toBe(h.api.printResult.mock.calls[0][1]);
  });
});
