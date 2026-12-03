import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const { ResilienceTab } = await import("@/components/upstream/ResilienceTab");

describe("ResilienceTab — background health check", () => {
  let container: HTMLDivElement;
  let root: ReturnType<typeof createRoot>;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
  });

  afterEach(async () => {
    await act(async () => root.unmount());
    container.remove();
  });

  function type(input: HTMLInputElement, value: string) {
    // React tracks the last value on the DOM node; a plain assignment does not
    // trigger its onChange handler, so go through the native prototype setter.
    const setter = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )!.set!;
    setter.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function render(ms: number, onChange: (ms: number) => void) {
    return act(async () => {
      root.render(
        <ResilienceTab
          healthCheckIntervalMs={ms}
          alwaysAvailable={false}
          keyErrorAction="cooldown"
          keyErrorThreshold={0}
          keyCooldownDurationMs={30000}
          keyErrorRules={[]}
          onHealthCheckIntervalChange={onChange}
          onAlwaysAvailableChange={vi.fn()}
          onActionChange={vi.fn()}
          onThresholdChange={vi.fn()}
          onCooldownChange={vi.fn()}
          onRulesChange={vi.fn()}
        />,
      );
    });
  }

  it("shows the 5-minute default in seconds and emits milliseconds on change", async () => {
    const onChange = vi.fn();
    await render(300_000, onChange);
    const input = container.querySelector<HTMLInputElement>("#u-hc-interval");
    expect(input).not.toBeNull();
    expect(input!.value).toBe("300");

    await act(async () => {
      type(input!, "60");
    });
    expect(onChange).toHaveBeenCalledWith(60_000);
  });

  it("accepts 0 to disable probing for this upstream", async () => {
    const onChange = vi.fn();
    await render(300_000, onChange);
    const input = container.querySelector<HTMLInputElement>("#u-hc-interval")!;
    await act(async () => {
      type(input, "0");
    });
    expect(onChange).toHaveBeenCalledWith(0);
  });
});