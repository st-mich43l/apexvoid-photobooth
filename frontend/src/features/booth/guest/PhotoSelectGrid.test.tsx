import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Shot } from "../../../shared/types";
import { PhotoSelectGrid } from "./PhotoSelectGrid";
import { DOUBLE_TAP_MS, usePhotoSelection, type PhotoSelection } from "../photoSelection";

afterEach(() => { cleanup(); vi.useRealTimers(); });

// PR #79: the review grid loads the eight candidates from generated thumbnails,
// not from eight full-size previews at once.
const shots = (n: number): Shot[] => Array.from({ length: n }, (_, i) => ({ slot: i, mediaId: `m${i}`, simulated: false }));
const urlFor = vi.fn((id: string, kind: "preview" | "thumb") => `/media/${id}/${kind}`);

const fakeSelection = (order: Record<string, number> = {}, toggle = vi.fn()): PhotoSelection => ({
  selectedIds: Object.keys(order), orderOf: (id) => order[id] ?? 0, toggle, count: Object.keys(order).length, required: 6, remaining: 6 - Object.keys(order).length,
  complete: false, notice: null, slots: [], submit: async () => {}, submitting: false,
});

describe("PhotoSelectGrid", () => {
  it("shows all eight candidates and requests every one as a thumbnail, never a full preview", () => {
    urlFor.mockClear();
    const { container } = render(<PhotoSelectGrid candidates={shots(8)} selection={fakeSelection()} mediaUrl={urlFor} />);
    expect(screen.getAllByRole("button", { pressed: false })).toHaveLength(8);
    const sources = [...container.querySelectorAll("img")].map((i) => i.getAttribute("src"));
    expect(sources).toHaveLength(8);
    for (const src of sources) expect(src).toMatch(/\/thumb$/);
    expect(urlFor.mock.calls.every(([, kind]) => kind === "thumb")).toBe(true);
  });

  it("lays the candidates out in capture order whatever order they arrive in", () => {
    const { container } = render(<PhotoSelectGrid candidates={[...shots(8)].reverse()} selection={fakeSelection()} mediaUrl={urlFor} />);
    expect([...container.querySelectorAll("button.g-pick-tile")].map((b) => b.getAttribute("data-slot"))).toEqual(["0", "1", "2", "3", "4", "5", "6", "7"]);
  });

  it("reports one candidate that cannot load without breaking the others, and lets the guest retry only that one", () => {
    vi.useFakeTimers();
    const status = vi.fn();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { container } = render(<PhotoSelectGrid candidates={shots(8)} selection={fakeSelection()} mediaUrl={urlFor} onImageStatus={status} />);
    const imgs = () => [...container.querySelectorAll("img")];
    // every other candidate decodes
    imgs().forEach((image, i) => {
      if (i === 3) return;
      Object.defineProperties(image, { naturalWidth: { configurable: true, value: 640 }, naturalHeight: { configurable: true, value: 427 } });
      fireEvent.load(image);
    });
    // candidate 3 fails, is retried automatically twice and then offers a manual retry
    fireEvent.error(imgs()[3]);
    act(() => { vi.advanceTimersByTime(500); });
    fireEvent.error(imgs()[3]);
    act(() => { vi.advanceTimersByTime(1400); });
    fireEvent.error(imgs()[3]);
    expect(status).toHaveBeenCalledWith("m3", false);
    for (const id of ["m0", "m1", "m2", "m4", "m5", "m6", "m7"]) expect(status).toHaveBeenCalledWith(id, true);
    const retry = screen.getAllByRole("button", { name: "Retry" });
    expect(retry).toHaveLength(1);
    fireEvent.click(retry[0]);
    expect(imgs()[3].getAttribute("src")).toContain("retry=3");
    expect(imgs()[2].getAttribute("src")).not.toContain("retry");
    warn.mockRestore();
  });

  it("selecting and unselecting a photo toggles it exactly once per tap and shows its pick order", () => {
    let now = 1000;
    const clock = () => now;
    function Harness() {
      const selection = usePhotoSelection("S1", shots(8), 2, clock);
      return <PhotoSelectGrid candidates={shots(8)} selection={selection} mediaUrl={urlFor} />;
    }
    const { container } = render(<Harness />);
    const tile = (slot: number) => container.querySelector(`button[data-slot="${slot}"]`)!;
    const badge = (slot: number) => tile(slot).querySelector(".g-pick-badge")!.textContent;
    const tap = (slot: number) => { now += DOUBLE_TAP_MS + 50; fireEvent.click(tile(slot)); };
    tap(2);
    expect(tile(2).getAttribute("aria-pressed")).toBe("true");
    expect(badge(2)).toBe("1");
    tap(5);
    expect(badge(5)).toBe("2");
    tap(2);
    expect(tile(2).getAttribute("aria-pressed")).toBe("false");
    expect(badge(5)).toBe("1");
  });

  it("marks selected tiles as pressed with their order, and disables every tile while the selection is being sent", () => {
    const { container, rerender } = render(<PhotoSelectGrid candidates={shots(8)} selection={fakeSelection({ m4: 1, m1: 2 })} mediaUrl={urlFor} />);
    expect(screen.getByRole("button", { name: /Photo 5, selected as number 1/ }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByRole("button", { name: /Photo 2, selected as number 2/ }).getAttribute("aria-pressed")).toBe("true");
    expect(screen.getAllByRole("button", { pressed: true })).toHaveLength(2);
    rerender(<PhotoSelectGrid candidates={shots(8)} selection={fakeSelection({ m4: 1 })} mediaUrl={urlFor} disabled />);
    expect([...container.querySelectorAll<HTMLButtonElement>("button.g-pick-tile")].every((b) => b.disabled)).toBe(true);
  });
});
