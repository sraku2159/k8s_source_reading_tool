import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

/** トレースの一覧を開き、上にある記録の操作を返す。 */
async function openControl(traces: FakeServices["traces"]) {
  renderAt(routes, "/traces", createFakeTransport({ traces }));
  return screen.findByRole("region", { name: "画面の外から送るときの記録" });
}

/** 記録の途中かどうかを変数で持つ偽の記録。 */
function fakeRecorder() {
  const state = { recording: false, traceId: "", starts: 0, stops: 0 };
  const traces: FakeServices["traces"] = {
    getRecording: () => ({ recording: state.recording, traceId: state.traceId }),
    startRecording: () => {
      state.starts++;
      state.recording = true;
      state.traceId = "t1";
      return { traceId: "t1" };
    },
    stopRecording: () => {
      state.stops++;
      state.recording = false;
      state.traceId = "";
      return { traceId: "t1" };
    },
  };
  return { state, traces };
}

describe("RecordingControl", () => {
  it("starts recording without a submission and links to the trace being recorded", async () => {
    const { state, traces } = fakeRecorder();
    const control = await openControl(traces);
    const button = await within(control).findByRole("button", { name: "記録を始める" });
    expect(button.getAttribute("aria-describedby")).toBeTruthy();
    expect(document.getElementById(button.getAttribute("aria-describedby") ?? "")?.textContent).toBe(
      "kubectl など、この画面の外から送る前に押します",
    );
    expect(control.textContent).toContain("関係する処理への絞り込みはしません");

    fireEvent.click(button);
    const link = await within(control).findByRole("link", { name: "記録中のトレースを見る" });
    expect(link.getAttribute("href")).toBe("/traces/t1");
    expect(within(control).getByLabelText("記録の状態").textContent).toBe("記録中");
    expect(within(control).queryByRole("button", { name: "記録を始める" })).toBeNull();
    expect(state.starts).toBe(1);
  });

  it("shows the recording already running instead of an error", async () => {
    const recorder = fakeRecorder();
    const control = await openControl({
      ...recorder.traces,
      startRecording: () => {
        // 読んでから押すまでに、ほかの送信が記録を始めた。
        recorder.state.recording = true;
        recorder.state.traceId = "t7";
        throw new ConnectError("recording t7 is in progress", Code.AlreadyExists);
      },
    });
    fireEvent.click(await within(control).findByRole("button", { name: "記録を始める" }));
    const link = await within(control).findByRole("link", { name: "記録中のトレースを見る" });
    expect(link.getAttribute("href")).toBe("/traces/t7");
    expect(within(control).queryByRole("alert")).toBeNull();
  });

  it("says no component is running when recording cannot start", async () => {
    const control = await openControl({
      startRecording: () => {
        throw new ConnectError("no running component", Code.FailedPrecondition);
      },
    });
    fireEvent.click(await within(control).findByRole("button", { name: "記録を始める" }));
    expect((await within(control).findByRole("alert")).textContent).toBe(
      "記録の開始に失敗しました。動いているコンポーネントがないので、記録を始められません（failed_precondition）: no running component",
    );
    expect(within(control).getByRole("button", { name: "記録を始める" })).toBeTruthy();
  });

  it("shows other errors as they are", async () => {
    const control = await openControl({
      startRecording: () => {
        throw new ConnectError("backend is down", Code.Unavailable);
      },
    });
    fireEvent.click(await within(control).findByRole("button", { name: "記録を始める" }));
    expect((await within(control).findByRole("alert")).textContent).toBe(
      "記録の開始に失敗しました。バックエンドにつながりません（unavailable）: backend is down",
    );
  });

  it("stops the recording and offers to start again", async () => {
    const { state, traces } = fakeRecorder();
    state.recording = true;
    state.traceId = "t1";
    const control = await openControl(traces);
    fireEvent.click(await within(control).findByRole("button", { name: "記録を終える" }));
    expect(await within(control).findByRole("button", { name: "記録を始める" })).toBeTruthy();
    expect(within(control).queryByRole("link", { name: "記録中のトレースを見る" })).toBeNull();
    expect(state.stops).toBe(1);
  });
});
