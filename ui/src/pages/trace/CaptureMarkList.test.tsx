import type { MessageInitShape } from "@bufbuild/protobuf";
import { cleanup, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const sync = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

const trace = (result: MessageInitShape<typeof TraceSchema>["result"]): MessageInitShape<typeof TraceSchema> => ({
  id: "t1",
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    { id: "s2", component: "kube-controller-manager", function: sync },
  ],
  result,
});

function open(t: MessageInitShape<typeof TraceSchema>) {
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

  it("shows nothing when the trace took no snapshot at an entry", async () => {
    open(trace({ finishedAt: { seconds: 160n } }));
    await screen.findByRole("list", { name: "ステップ" });
    expect(screen.queryByRole("region", { name: "関数の入口で取ったスナップショット" })).toBeNull();
  });
});
