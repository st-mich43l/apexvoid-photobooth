import { describe, expect, it } from "vitest";
import { candidateArea, rectStyle, sameShape, turnedStyle } from "./captureGeometry";
import { shootingArea } from "../../test/shootingFixtures";

// The crop rules themselves are tested where they live (internal/templates/shooting_test.go); here only the drawing.
describe("drawing the shooting area", () => {
  it("places a fraction rectangle in its picture", () => {
    expect(rectStyle({ x: 0.1, y: 0.25, w: 0.8, h: 0.5 })).toEqual({ left: "10%", top: "25%", width: "80%", height: "50%" });
  });

  it("treats preview rounding as the same shape and a different aspect ratio as different", () => {
    expect(sameShape(1.5, 640 / 427)).toBe(true);
    expect(sameShape(1.5, 4 / 3)).toBe(false);
    expect(sameShape(1.5, 16 / 9)).toBe(false);
    expect(sameShape(0, 1.5)).toBe(false);
  });

  it("turns the live picture to fill a box of the turned shape, mirroring after the turn", () => {
    expect(turnedStyle(0, 1.5, true)).toBeUndefined(); // the default fit and the mirror class apply
    const portrait = turnedStyle(90, 2 / 3, false)!; // a 3:2 stream shown 2:3
    expect(parseFloat(portrait.width as string)).toBeCloseTo(150, 6);
    expect(parseFloat(portrait.height as string)).toBeCloseTo(100 * 2 / 3, 6);
    expect(portrait.transform).toBe("translate(-50%, -50%) rotate(90deg)");
    expect(turnedStyle(270, 2 / 3, true)!.transform).toBe("translate(-50%, -50%) scaleX(-1) rotate(270deg)");
    expect(turnedStyle(180, 1.5, false)).toMatchObject({ width: "100%", height: "100%" });
  });

  it("shows on a candidate what its window keeps, and what every window keeps while it is not chosen", () => {
    const a = { x: 0.1, y: 0, w: 0.8, h: 1 }, b = { x: 0, y: 0.2, w: 1, h: 0.6 }, safe = { x: 0.1, y: 0.2, w: 0.8, h: 0.6 };
    const area = shootingArea({ rect: safe, mode: "common", photoAreas: [a, b] });
    expect(candidateArea(area, 0)).toEqual(safe);
    expect(candidateArea(area, 1)).toEqual(a);
    expect(candidateArea(area, 2)).toEqual(b);
    expect(candidateArea(area, 3)).toBeUndefined();
    expect(candidateArea(shootingArea({ meaningful: false }), 0)).toBeUndefined(); // too little in common to draw
    expect(candidateArea(shootingArea({ rect: { x: 0, y: 0, w: 1, h: 1 } }), 0)).toBeUndefined(); // nothing is cut
    expect(candidateArea(undefined, 1)).toBeUndefined();
  });
});
