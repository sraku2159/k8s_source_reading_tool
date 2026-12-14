import { cleanup, render } from "@testing-library/react";
import { Position } from "@xyflow/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defaultTokens } from "../../ui/tokens";
import { UiProvider } from "../../ui/UiProvider";
import type { FlowDirection } from "./flow";
import { PassingEdge } from "./PassingEdge";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

/** prefers-reduced-motion の問い合わせにだけ reduce で答える matchMedia を置く。 */
function stubReducedMotion(reduce: boolean) {
  vi.stubGlobal("matchMedia", (query: string): MediaQueryList => ({
    matches: reduce && query === "(prefers-reduced-motion: reduce)",
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }));
}

function renderEdge(direction: FlowDirection = "forward") {
  return render(
    <UiProvider>
      <svg>
        <PassingEdge
          id="kube-apiserver->etcd"
          source="kube-apiserver"
          target="etcd"
          sourceX={0}
          sourceY={0}
          sourcePosition={Position.Left}
          targetX={-100}
          targetY={40}
          targetPosition={Position.Right}
          data={{ passed: true, direction }}
        />
      </svg>
    </UiProvider>,
  );
}

describe("PassingEdge", () => {
  it("draws a dot flowing along the line in the direction processing goes", () => {
    stubReducedMotion(false);
    const { container } = renderEdge("backward");
    const path = container.querySelector("path.react-flow__edge-path")?.getAttribute("d");
    const motion = container.querySelector(".kd-flow-dot animateMotion");
    expect(motion?.getAttribute("path")).toBe(path);
    expect(motion?.getAttribute("keyPoints")).toBe("1;0");
    expect(motion?.getAttribute("repeatCount")).toBe("indefinite");
    expect(motion?.getAttribute("dur")).toBe(defaultTokens.motion.flowDot);
  });

  it("flows from the start of the line to its end when processing goes the way the line is drawn", () => {
    stubReducedMotion(false);
    const { container } = renderEdge("forward");
    expect(container.querySelector(".kd-flow-dot animateMotion")?.getAttribute("keyPoints")).toBe("0;1");
  });

  it("keeps the line but draws no moving dot when reduced motion is requested", () => {
    stubReducedMotion(true);
    const { container } = renderEdge();
    expect(container.querySelector("path.react-flow__edge-path")).not.toBeNull();
    expect(container.querySelector(".kd-flow-dot")).toBeNull();
  });
});
