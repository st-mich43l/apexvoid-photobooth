import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { shootingArea } from "../../test/shootingFixtures";
import type { ShootingArea } from "../../shared/types";

const h = vi.hoisted(() => ({ ask: vi.fn() }));
vi.mock("../../shared/api", () => ({ api: { shootingArea: h.ask } }));
import { useShootingArea } from "./useShootingArea";

afterEach(() => { cleanup(); h.ask.mockReset(); });

describe("asking the backend for the shooting area", () => {
  it("asks again when anything it depends on changes, and never shows a late or foreign answer", async () => {
    const answers: Array<(a: ShootingArea) => void> = [];
    h.ask.mockImplementation(() => new Promise<ShootingArea>((resolve) => answers.push(resolve)));
    const { result, rerender } = renderHook(({ frame, key }) => useShootingArea(frame, "", key), { initialProps: { frame: "four", key: "S1" } });
    await waitFor(() => expect(answers.length).toBe(1));
    rerender({ frame: "four", key: "S2" }); // the next guest
    await waitFor(() => expect(answers.length).toBe(2));
    answers[1](shootingArea({ frameId: "four", liveAspect: 1.5 }));
    await waitFor(() => expect(result.current?.liveAspect).toBe(1.5));
    answers[0](shootingArea({ frameId: "four", liveAspect: 9 })); // the previous session's answer arrives late
    await Promise.resolve();
    expect(result.current?.liveAspect).toBe(1.5);
    rerender({ frame: "strip", key: "S2" }); // another frame: the old frame's area is not shown while asking
    expect(result.current).toBeUndefined();
  });

  it("shows nothing when the backend cannot answer", async () => {
    h.ask.mockRejectedValue(new Error("no"));
    const { result } = renderHook(() => useShootingArea("four", "", "k"));
    await waitFor(() => expect(h.ask).toHaveBeenCalled());
    expect(result.current).toBeUndefined();
  });
});
