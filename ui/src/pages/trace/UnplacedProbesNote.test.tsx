import { create } from "@bufbuild/protobuf";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ResultSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { MemoryRouter } from "react-router";
import { UiProvider } from "../../ui/UiProvider";
import { UnplacedProbesNote } from "./UnplacedProbesNote";

afterEach(cleanup);

describe("UnplacedProbesNote", () => {
  it("置けなかった定義がなければ何も出さない", () => {
    render(
      <UiProvider>
        <UnplacedProbesNote trace={create(TraceSchema)} />
      </UiProvider>,
    );
    expect(screen.queryByRole("alert", { name: "観測しなかった定義" })).toBeNull();
  });

  it("コンポーネントごとに、観測しなかった定義と理由と関連付けが弱くなることを出す", () => {
    const header = {
      unplaced: {
        "kube-scheduler": {
          probes: [
            { id: "scheduler-schedule-one", function: "pkg.scheduleOne", point: "entry", reason: "function-missing" },
          ],
        },
      },
    };
    render(
      <UiProvider>
        <UnplacedProbesNote trace={create(TraceSchema, { header })} />
      </UiProvider>,
    );
    const note = screen.getByRole("alert", { name: "観測しなかった定義" });
    expect(note.textContent).toContain("この観測を使う関連付けは弱くなります。");
    expect(note.textContent).toContain("kube-scheduler");
    expect(note.textContent).toContain(
      "scheduler-schedule-one（pkg.scheduleOne の入口）: 今のビルドのソースに、この関数がありません。",
    );
    expect(note.textContent).toContain("記録の途中なので、記録を始めたときの状態です。");
    expect(screen.queryByRole("link")).toBeNull(); // ソースにない関数は、定義を直しても観測できるとは限らない
  });

  it("記録の途中から観測した定義は、観測しなかった定義と分けて出す", () => {
    const result = create(ResultSchema, {
      unplaced: {
        "kube-scheduler": {
          probes: [
            {
              id: "my-bind",
              function: "pkg.bind",
              point: "entry",
              reason: "rejected",
              until: { seconds: 1n },
            },
          ],
        },
      },
    });
    render(
      <UiProvider>
        <UnplacedProbesNote trace={create(TraceSchema, { result })} />
      </UiProvider>,
    );
    expect(screen.queryByRole("alert", { name: "観測しなかった定義" })).toBeNull();
    const note = screen.getByRole("alert", { name: "記録の途中から観測した定義" });
    expect(note.textContent).toContain("my-bind（pkg.bind の入口）");
    expect(note.textContent).toContain("に観測を始めました。");
  });

  it("トレーサーが外した定義は、理由と、直すページへのリンクを出す", () => {
    const result = create(ResultSchema, {
      unplaced: {
        "kube-scheduler": {
          probes: [
            { id: "my-bind", function: "pkg.bind", point: "entry", reason: "rejected", detail: "no variable pdo" },
          ],
        },
      },
    });
    render(
      <UiProvider>
        <MemoryRouter>
          <UnplacedProbesNote trace={create(TraceSchema, { result })} />
        </MemoryRouter>
      </UiProvider>,
    );
    const note = screen.getByRole("alert", { name: "観測しなかった定義" });
    expect(note.textContent).toContain("外して記録しました。");
    expect(note.textContent).toContain(
      "my-bind（pkg.bind の入口）: トレーサーがこの定義を観測できないので外しました。",
    );
    expect(note.querySelector("details")?.textContent).toContain("no variable pdo");
    expect(note.textContent).not.toContain("記録の途中なので");
    const link = screen.getByRole("link", { name: "kube-scheduler の観測する箇所" });
    expect(link.getAttribute("href")).toBe("/components/kube-scheduler/probes");
  });
});
