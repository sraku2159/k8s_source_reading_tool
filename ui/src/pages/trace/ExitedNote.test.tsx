import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { ExitedNote } from "./ExitedNote";
import type { RestartMarkRow } from "./traceView";

afterEach(cleanup);

const show = (exited: string[], restarts: RestartMarkRow[] = []) =>
  render(
    <UiProvider>
      <ExitedNote exited={exited} restarts={restarts} />
    </UiProvider>,
  );

describe("ExitedNote", () => {
  it("終わっていたコンポーネントがなければ何も出さない", () => {
    show([]);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("飛ばしたコンポーネントの名前を出す", () => {
    show(["kube-scheduler", "kube-proxy"]);
    expect(screen.getByRole("alert").textContent).toContain(
      "記録を始めたとき、kube-scheduler、kube-proxy のプロセスは終わっていたので、飛ばして記録を始めました。",
    );
  });

  it("起動し直したあとのステップが入っていることを書く。記録に入っていない起動し直しには書かない", () => {
    show(
      ["kube-scheduler", "kube-proxy"],
      [
        { component: "kube-scheduler", reason: "leader-lost" },
        { component: "kube-proxy", reason: "unrecorded" },
      ],
    );
    const text = screen.getByRole("alert").textContent;
    expect(text).toContain("kube-scheduler は記録の途中に起動し直したので、そのあとのステップは入っています。");
    expect(text).toContain("飛ばして記録を始めました。kube-proxy のステップは、このトレースに入っていません。");
  });

  it("飛ばしたコンポーネントがどれも途中から記録に入っていれば、入っていないとは書かない", () => {
    show(["kube-scheduler"], [{ component: "kube-scheduler", reason: "leader-lost" }]);
    expect(screen.getByRole("alert").textContent).not.toContain("入っていません");
  });
});
