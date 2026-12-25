import { act, cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const press = async (name: string) => {
  const button = await screen.findByRole("button", { name });
  await act(async () => {
    fireEvent.click(button);
  });
};

/** g1 を読み、読んでいるあいだにバックエンドがブレークポイントを1件ゴールに保存する。 */
const readAndSaveOne = async () => {
  let reading = false;
  let saved = 0;
  const goal = () => ({
    id: "g1",
    title: "ゴール",
    breakpoints: Array.from({ length: saved }, () => ({ component: "kube-scheduler" })),
  });
  renderAt(
    routes,
    "/goals/g1",
    createFakeTransport({
      goals: {
        getGoal: () => ({ goal: goal() }),
        getCurrentGoal: () => (reading ? { goal: goal() } : {}),
        openGoal: () => {
          reading = true;
          return {};
        },
        leaveGoal: () => {
          reading = false;
          return {};
        },
      },
    }),
  );
  await press("このゴールで読む");
  await screen.findByText("このゴールを読んでいます");
  saved = 1;
};

describe("ReadingPanel の件数", () => {
  it("やめたあとは、ゴールに保存した今の件数を出す", async () => {
    await readAndSaveOne();
    await press("このゴールをやめる");
    expect(await screen.findByText(/このゴールに保存した 1 件に替えます/)).toBeTruthy();
  });
});
