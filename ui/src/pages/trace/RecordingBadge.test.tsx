import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { RecordingBadge } from "./RecordingBadge";

afterEach(cleanup);

function renderBadge(finished: boolean) {
  return render(
    <UiProvider>
      <RecordingBadge finished={finished}>12:00</RecordingBadge>
    </UiProvider>,
  );
}

describe("RecordingBadge", () => {
  it("puts a pulsing dot before 記録中 without changing the text that is read", () => {
    const { container } = renderBadge(false);
    expect(screen.getByLabelText("記録の状態").textContent).toBe("記録中");
    const dot = container.querySelector(".kd-recording-dot");
    expect(dot?.getAttribute("aria-hidden")).toBe("true");
  });

  it("shows no dot once the recording has finished", () => {
    const { container } = renderBadge(true);
    expect(screen.getByLabelText("記録の状態").textContent).toBe("完了 12:00");
    expect(container.querySelector(".kd-recording-dot")).toBeNull();
    // 完了のチェックは飾りなので、読み上げない。
    expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  });
});
