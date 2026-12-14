import { act, cleanup, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "./routes";
import type { PageRoute } from "./routing";
import { FakePage } from "./testing/FakePage";
import { insertRoute, renderAt, runPageRouteContract } from "./testing/routeContract";

const fakeRoute: PageRoute = {
  id: "fake",
  path: "fake",
  Component: FakePage,
  goal: () => "試験用のページを見る",
};

// 本物のルーティングのツリーが契約を守る。
runPageRouteContract("routes", routes);

// 要件の「UI のツリーの途中に試験用のページを1つ足す」行。足すのはページの部品とルートの定義だけ。
const withFake = insertRoute(routes, "trace", fakeRoute);
runPageRouteContract("routes with a fake page in the middle of the tree", withFake);

describe("adding a page in the middle of the tree", () => {
  afterEach(cleanup);

  it("can navigate to the added page", async () => {
    const { router } = renderAt(withFake, "/traces/t1");
    await act(async () => {
      await router.navigate("/traces/t1/fake");
    });
    expect(screen.getByText("試験用のページ: t1")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "トレース t1" })).toBeTruthy();
    expect(router.state.matches.map((m) => m.route.id)).toEqual(["root", "traces", "trace", "fake"]);
  });

  it("leaves the original tree unchanged", () => {
    const ids = JSON.stringify(routes, (k, v: unknown) => (k === "Component" || k === "goal" ? undefined : v));
    expect(ids).not.toContain('"fake"');
  });
});
