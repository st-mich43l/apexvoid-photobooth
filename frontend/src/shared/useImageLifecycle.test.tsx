import { act, cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useImageLifecycle, type ImageLifecycleOptions } from "./useImageLifecycle";

function Probe(o: ImageLifecycleOptions & { onState?: (s: string) => void }) {
  const { state, imgProps, retry, attempt } = useImageLifecycle(o);
  o.onState?.(state);
  return <div data-state={state} data-attempt={attempt}><img {...imgProps} alt="" /><button onClick={retry}>retry</button></div>;
}
const stateOf = (c: HTMLElement) => c.querySelector("[data-state]")!.getAttribute("data-state");
const loaded = (img: HTMLImageElement, w = 400, h = 300) => {
  Object.defineProperties(img, { naturalWidth: { configurable: true, value: w }, naturalHeight: { configurable: true, value: h } });
  fireEvent.load(img);
};

afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("useImageLifecycle", () => {
  it("starts loading and becomes ready only for a decoded image with dimensions", () => {
    const { container } = render(<Probe src="/a" />);
    expect(stateOf(container)).toBe("loading");
    loaded(container.querySelector("img")!, 0, 0);
    expect(stateOf(container)).toBe("retrying"); // a zero-sized decode is a failure, never "ready"
    cleanup();
    const second = render(<Probe src="/b" />);
    loaded(second.container.querySelector("img")!);
    expect(stateOf(second.container)).toBe("ready");
  });

  it("a source change resets to loading in the same render and only the new request can complete", () => {
    const { container, rerender } = render(<Probe src="/a" />);
    loaded(container.querySelector("img")!);
    expect(stateOf(container)).toBe("ready");
    rerender(<Probe src="/b" />);
    expect(stateOf(container)).toBe("loading");
    expect(container.querySelector("img")!.getAttribute("src")).toBe("/b");
    loaded(container.querySelector("img")!);
    expect(stateOf(container)).toBe("ready");
  });

  it("rapid source changes (slider drag) end on the last source, with no leftover timers", () => {
    vi.useFakeTimers();
    const failed = vi.fn();
    const { container, rerender } = render(<Probe src="/p?v=0" onFailed={failed} />);
    for (let i = 1; i <= 30; i++) rerender(<Probe src={`/p?v=${i}`} onFailed={failed} />);
    expect(container.querySelector("img")!.getAttribute("src")).toBe("/p?v=30");
    loaded(container.querySelector("img")!);
    act(() => { vi.advanceTimersByTime(60_000); });
    expect(stateOf(container)).toBe("ready");
    expect(failed).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("a load that never finishes times out, retries a bounded number of times, then fails", () => {
    vi.useFakeTimers();
    const failed = vi.fn();
    const { container } = render(<Probe src="/slow" timeoutMs={1000} automaticRetries={1} retryDelaysMs={[100]} onFailed={failed} />);
    act(() => { vi.advanceTimersByTime(1000); });
    expect(stateOf(container)).toBe("retrying");
    act(() => { vi.advanceTimersByTime(100); });
    expect(container.querySelector("img")!.getAttribute("src")).toBe("/slow?retry=1");
    act(() => { vi.advanceTimersByTime(1000); });
    expect(stateOf(container)).toBe("failed");
    expect(failed).toHaveBeenCalledTimes(1);
    expect(failed).toHaveBeenCalledWith("load_timeout", 2);
    act(() => { vi.advanceTimersByTime(60_000); });
    expect(vi.getTimerCount()).toBe(0); // nothing keeps retrying after the bound
  });

  it("a manual retry starts a fresh bounded sequence", () => {
    vi.useFakeTimers();
    const { container, getByText } = render(<Probe src="/x" automaticRetries={0} />);
    fireEvent.error(container.querySelector("img")!);
    expect(stateOf(container)).toBe("failed");
    fireEvent.click(getByText("retry"));
    expect(stateOf(container)).toBe("loading");
    expect(container.querySelector("img")!.getAttribute("src")).toBe("/x?retry=1");
    loaded(container.querySelector("img")!);
    expect(stateOf(container)).toBe("ready");
  });

  it("unmounting cancels the timeout and any pending retry", () => {
    vi.useFakeTimers();
    const failed = vi.fn(), status = vi.fn();
    const { container, unmount } = render(<Probe src="/y" timeoutMs={500} onFailed={failed} onStatus={status} />);
    fireEvent.error(container.querySelector("img")!); // schedules an automatic retry
    unmount();
    act(() => { vi.advanceTimersByTime(60_000); });
    expect(failed).not.toHaveBeenCalled();
    expect(status).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });
});
