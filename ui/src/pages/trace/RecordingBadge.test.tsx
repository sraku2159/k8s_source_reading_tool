import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { RecordingBadge, recordingStateOf, type RecordingState } from "./RecordingBadge";

afterEach(cleanup);

function renderBadge(state: RecordingState) {
  return render(
    <UiProvider>
      <RecordingBadge state={state}>12:00</RecordingBadge>
    </UiProvider>,
  );
}

describe("RecordingBadge", () => {
  it("puts a pulsing dot before 記録中 without changing the text that is read", () => {
    const { container } = renderBadge("recording");
    expect(screen.getByLabelText("記録の状態").textContent).toBe("記録中");
    const dot = container.querySelector(".kd-recording-dot");
    expect(dot?.getAttribute("aria-hidden")).toBe("true");
  });

  it("shows no dot once the recording has finished", () => {
    const { container } = renderBadge("finished");
    expect(screen.getByLabelText("記録の状態").textContent).toBe("完了 12:00");
    expect(container.querySelector(".kd-recording-dot")).toBeNull();
    // 完了のチェックは飾りなので、読み上げない。
    expect(container.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  });

  it("tells a failed submission from a finished recording, in a trace and in a summary", () => {
    expect(recordingStateOf({ interrupted: false, submitFailure: { reason: "already exists" } })).toBe("submit-failed");
    expect(recordingStateOf({ interrupted: false, submitFailed: true })).toBe("submit-failed");
    expect(recordingStateOf({ interrupted: false, submitFailed: false })).toBe("finished");
    renderBadge("submit-failed");
    expect(screen.getByLabelText("記録の状態").textContent).toBe("送信に失敗 12:00");
  });

  it("tells a failed start from a finished recording, in a trace and in a summary", () => {
    expect(recordingStateOf({ interrupted: false, startError: "exited with code 1" })).toBe("start-failed");
    expect(recordingStateOf({ interrupted: false, startFailed: true })).toBe("start-failed");
    expect(recordingStateOf({ interrupted: false, startError: "", startFailed: false })).toBe("finished");
    renderBadge("start-failed");
    expect(screen.getByLabelText("記録の状態").textContent).toBe("起動に失敗 12:00");
  });

  it("tells an interrupted recording from a finished one", () => {
    expect(recordingStateOf(undefined, true)).toBe("interrupted");
    expect([undefined, { interrupted: false }, { interrupted: true }].map((r) => recordingStateOf(r))).toEqual([
      "recording",
      "finished",
      "interrupted",
    ]);
    renderBadge("interrupted");
    expect(screen.getByLabelText("記録の状態").textContent).toBe("途中で終了 12:00");
  });
});
