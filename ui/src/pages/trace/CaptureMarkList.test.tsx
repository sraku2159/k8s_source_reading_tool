import type { MessageInitShape } from "@bufbuild/protobuf";
import { cleanup, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const sync = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

type TraceInit = MessageInitShape<typeof TraceSchema>;

const trace = (result: TraceInit["result"], captureDeletions?: TraceInit["captureDeletions"]): TraceInit => ({
  id: "t1",
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    { id: "s2", component: "kube-controller-manager", function: sync },
  ],
  result,
  captureDeletions,
});

function open(t: TraceInit) {
  renderAt(routes, "/traces/t1", createFakeTransport({ traces: { getTrace: () => ({ trace: t }) } }));
}

describe("the snapshots taken at function entries on the trace page", () => {
  it("links each snapshot to the page that opens it and to the step that saw the same call", async () => {
    open(
      trace({
        finishedAt: { seconds: 160n },
        captures: [
          {
            capture: "c1",
            component: "kube-controller-manager",
            function: sync,
            goroutine: 9n,
            paused: { nanos: 3_000_000 },
            step: "s2",
          },
          { capture: "c2", component: "kube-controller-manager", function: sync, goroutine: 11n },
        ],
        captureSkips: [
          { component: "kube-controller-manager", function: sync, reason: "over-budget" },
          { component: "kube-controller-manager", function: sync, reason: "over-budget" },
        ],
      }),
    );
    const section = await screen.findByRole("region", { name: "関数の入口で取ったスナップショット" });
    const first = within(section).getByRole("listitem", { name: "関数の入口のスナップショット c1" });
    expect(first.textContent).toContain("kube-controller-manager の deployment.(*DeploymentController).syncDeployment");
    expect(first.textContent).toContain("goroutine 9");
    expect(first.textContent).toContain("止めた時間 3 ミリ秒");
    expect(
      within(first).getByRole("link", { name: "スナップショット c1 の goroutine を見る" }).getAttribute("href"),
    ).toBe("/snapshots/captures/c1");
    expect(within(first).getByRole("link", { name: "ステップ 2" }).getAttribute("href")).toBe("/traces/t1/steps/s2");
    const second = within(section).getByRole("listitem", { name: "関数の入口のスナップショット c2" });
    expect(within(second).queryByRole("link", { name: /^ステップ/ })).toBeNull();
    expect(within(section).getByRole("list", { name: "スナップショットを取らなかった入口" }).textContent).toBe(
      "kube-controller-manager の deployment.(*DeploymentController).syncDeployment: 2 回。ディスクの上限に達したため",
    );
  });

  it("says when and why a snapshot was deleted, in place of the link that would open it", async () => {
    const at = { seconds: BigInt(Date.UTC(2026, 11, 21, 7, 30, 5) / 1000) };
    open(
      trace(
        {
          finishedAt: { seconds: 160n },
          captures: [
            { capture: "c1", component: "kube-controller-manager", function: sync, goroutine: 9n, step: "s2" },
            { capture: "c2", component: "kube-controller-manager", function: sync, goroutine: 11n },
            { capture: "c3", component: "kube-controller-manager", function: sync, goroutine: 12n },
          ],
        },
        [
          { capture: "c1", at, reason: "space" },
          { capture: "c3", at, reason: "unknown-reason" },
        ],
      ),
    );
    const section = await screen.findByRole("region", { name: "関数の入口で取ったスナップショット" });
    const first = within(section).getByRole("listitem", { name: "関数の入口のスナップショット c1" });
    const when = new Date(Date.UTC(2026, 11, 21, 7, 30, 5));
    const pad = (n: number) => String(n).padStart(2, "0");
    const local = `${when.getFullYear()}-${pad(when.getMonth() + 1)}-${pad(when.getDate())} ${pad(when.getHours())}:${pad(when.getMinutes())}:${pad(when.getSeconds())}`;
    expect(first.textContent).toContain(`置き場所の上限のため、${local} に消しました`);
    expect(within(first).queryByRole("link", { name: /goroutine を見る/ })).toBeNull();
    // 同じ呼び出しを観測したステップへは、消したあとも移れる。
    expect(within(first).getByRole("link", { name: "ステップ 2" })).toBeTruthy();
    const second = within(section).getByRole("listitem", { name: "関数の入口のスナップショット c2" });
    expect(within(second).getByRole("link", { name: "スナップショット c2 の goroutine を見る" })).toBeTruthy();
    const third = within(section).getByRole("listitem", { name: "関数の入口のスナップショット c3" });
    expect(third.textContent).toContain(`${local} に消しました（理由は分かりません）`);
  });

  it("shows nothing when the trace took no snapshot at an entry", async () => {
    open(trace({ finishedAt: { seconds: 160n } }));
    await screen.findByRole("list", { name: "ステップ" });
    expect(screen.queryByRole("region", { name: "関数の入口で取ったスナップショット" })).toBeNull();
  });
});
