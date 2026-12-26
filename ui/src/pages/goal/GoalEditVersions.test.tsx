import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { cleanup, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const kcm = "kube-controller-manager";

const summary = (id: string, ms: number, edits: Record<string, string>) => ({
  id,
  startedAt: timestampFromMs(ms),
  object: { gvk: { group: "apps", version: "v1", kind: "Deployment" }, namespace: "default", name: id },
  edits,
});

const openGoal = (traceIds: string[], services: FakeServices) =>
  renderAt(
    routes,
    "/goals/g1",
    createFakeTransport({
      ...services,
      goals: { getGoal: () => ({ goal: { id: "g1", title: "Pod を増やすのはだれか", traces: traceIds } }) },
    }),
  );

describe("GoalEditVersions", () => {
  it("shows only the versions that the goal's traces ran with", async () => {
    openGoal(["mine"], {
      traces: {
        listTraces: () => ({
          traces: [
            summary("mine", 2_000, { [kcm]: "v-goal000000" }),
            summary("other", 3_000, { [kcm]: "v-other00000" }),
          ],
        }),
      },
      sourceEdits: {
        listSourceEdits: (req) =>
          req.component === kcm
            ? {
                edits: [
                  { id: "v-goal000000", note: "ゴールのバージョン", files: [{ path: "a.go" }] },
                  { id: "v-other00000", note: "ほかのバージョン", files: [{ path: "b.go" }] },
                ],
              }
            : {},
      },
    });
    const section = await screen.findByRole("region", { name: `${kcm} のバージョン` });
    expect(within(section).getByRole("article", { name: "バージョン v-goal000000" }).textContent).toContain(
      "ゴールのバージョン",
    );
    expect(within(section).queryByText("ほかのバージョン")).toBeNull();
    expect(within(section).getByRole("link", { name: "すべてのバージョンを見る" }).getAttribute("href")).toBe(
      `/components/${kcm}/edits`,
    );
  });

  it("says the goal's traces ran without edits", async () => {
    openGoal(["mine"], { traces: { listTraces: () => ({ traces: [summary("mine", 1, {})] }) } });
    expect(await screen.findByText("このゴールのトレースはどれもソースを書き換えずに取ったものです。")).toBeTruthy();
  });

  it("shows nothing about versions while the goal has no trace", async () => {
    openGoal([], {});
    await screen.findByRole("heading", { name: "Pod を増やすのはだれか" });
    expect(screen.queryByRole("heading", { name: "このゴールのトレースを取ったバージョン" })).toBeNull();
  });
});
