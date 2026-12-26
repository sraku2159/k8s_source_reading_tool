import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import { OverheadMeasurementState, type MeasureOverheadRequest } from "../../gen/ui/v1/ui_pb";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { UiProvider } from "../../ui/UiProvider";
import { OverheadMeasure } from "./OverheadMeasure";
import { useOverheadMeasurement } from "./useOverheadMeasurement";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function Harness({ manifest, busy = false }: { manifest: string; busy?: boolean }) {
  const measurement = useOverheadMeasurement({ intervalMs: 10 });
  return <OverheadMeasure manifest={manifest} busy={busy} measurement={measurement} />;
}

function renderMeasure(traces: FakeServices["traces"], manifest = "kind: Pod\n", busy = false) {
  return render(
    <UiProvider>
      <ApiProvider transport={createFakeTransport({ traces })}>
        <MemoryRouter>
          <Harness manifest={manifest} busy={busy} />
        </MemoryRouter>
      </ApiProvider>
    </UiProvider>,
  );
}

describe("OverheadMeasure", () => {
  it("starts with the manifest and the runs, follows the state while running, and links the trace", async () => {
    const requests: MeasureOverheadRequest[] = [];
    let state = OverheadMeasurementState.IDLE;
    let reads = 0;
    renderMeasure({
      measureOverhead: (req) => {
        requests.push(req);
        state = OverheadMeasurementState.RUNNING;
        return { runs: req.runs };
      },
      getOverheadMeasurement: () => {
        reads++;
        // 測り始めてから3回目に読んだときに終わる。
        if (state === OverheadMeasurementState.RUNNING && reads >= 4) {
          state = OverheadMeasurementState.SUCCEEDED;
        }
        return { state, name: "example", runs: 7, traceId: state === OverheadMeasurementState.SUCCEEDED ? "t9" : "" };
      },
    });
    const button = await screen.findByRole("button", { name: "測る" });
    fireEvent.change(screen.getByLabelText(/それぞれ送る回数/), { target: { value: "7" } });
    fireEvent.click(button);
    expect(await screen.findByText(/example を 7 回ずつ送って測っています/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "測る" })).toHaveProperty("disabled", true);
    const link = await screen.findByRole("link", { name: "結果のトレース t9" });
    expect(link.getAttribute("href")).toBe("/traces/t9");
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({ manifest: "kind: Pod\n", runs: 7 });
  });

  it("shows a measurement already running when the page opens", async () => {
    renderMeasure({
      getOverheadMeasurement: () => ({ state: OverheadMeasurementState.RUNNING, name: "web", runs: 15 }),
    });
    expect(await screen.findByText(/web を 15 回ずつ送って測っています/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "測る" })).toHaveProperty("disabled", true);
  });

  it("does not start with runs out of range, an empty manifest or while recording", async () => {
    const { unmount } = renderMeasure({ getOverheadMeasurement: () => ({ state: OverheadMeasurementState.IDLE }) });
    const input = await screen.findByLabelText(/それぞれ送る回数/);
    expect(input).toHaveProperty("value", "15");
    for (const bad of ["0", "101", ""]) {
      fireEvent.change(input, { target: { value: bad } });
      expect(screen.getByRole("button", { name: "測る" })).toHaveProperty("disabled", true);
      expect(screen.getByRole("alert").textContent).toBe("送る回数は 1〜100 の整数で入れてください。");
    }
    unmount();
    renderMeasure({}, "  ");
    expect((await screen.findByRole("button", { name: "測る" })).hasAttribute("disabled")).toBe(true);
    cleanup();
    renderMeasure({}, "kind: Pod\n", true);
    expect((await screen.findByRole("button", { name: "測る" })).hasAttribute("disabled")).toBe(true);
  });

  it("explains why it could not start", async () => {
    renderMeasure({
      measureOverhead: () => {
        throw new ConnectError("recording", Code.AlreadyExists);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "測る" }));
    expect((await screen.findByRole("alert")).textContent).toBe(
      "オーバーヘッドの測定の開始に失敗しました。オーバーヘッドを測っている途中か、記録の途中です。終わってから試してください。元のエラーを見る[already_exists] recording",
    );
  });

  it("shows a failed measurement with its reason and the trace it recorded", async () => {
    renderMeasure({
      getOverheadMeasurement: () => ({
        state: OverheadMeasurementState.FAILED,
        name: "web",
        runs: 15,
        traceId: "t3",
        error: "watch timed out",
      }),
    });
    const alert = await screen.findByLabelText("オーバーヘッドの測定の状態");
    expect(alert.textContent).toContain(
      "web のオーバーヘッドの測定に失敗しました。原因は「元のエラーを見る」で確かめてください。元のエラーを見るwatch timed out",
    );
    expect(screen.getByRole("link", { name: "記録したトレース t3" }).getAttribute("href")).toBe("/traces/t3");
  });

  it("says when the state cannot be read, and reads again on request", async () => {
    let fail = true;
    renderMeasure({
      getOverheadMeasurement: () => {
        if (fail) {
          throw new ConnectError("down", Code.Unavailable);
        }
        return { state: OverheadMeasurementState.SUCCEEDED, name: "web", runs: 15, traceId: "t1" };
      },
    });
    expect((await screen.findByLabelText("オーバーヘッドの測定の状態")).textContent).toContain(
      "オーバーヘッドの測定の状態の取得に失敗しました。バックエンドにつながりません。元のエラーを見る[unavailable] down",
    );
    fail = false;
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "読み直す" })));
    expect(await screen.findByRole("link", { name: "結果のトレース t1" })).toBeTruthy();
  });
});
