import { create } from "@bufbuild/protobuf";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { HeaderSchema } from "../../gen/trace/v1/trace_pb";
import { UiProvider } from "../../ui/UiProvider";
import { UnplacedProbesNote } from "./UnplacedProbesNote";

afterEach(cleanup);

describe("UnplacedProbesNote", () => {
  it("置けなかった定義がなければ何も出さない", () => {
    render(
      <UiProvider>
        <UnplacedProbesNote header={create(HeaderSchema)} />
      </UiProvider>,
    );
    expect(screen.queryByRole("alert", { name: "観測しなかった定義" })).toBeNull();
  });

  it("コンポーネントごとに、観測しなかった定義と理由と関連付けが弱くなることを出す", () => {
    const header = create(HeaderSchema, {
      unplaced: {
        "kube-scheduler": {
          probes: [
            { id: "scheduler-schedule-one", function: "pkg.scheduleOne", point: "entry", reason: "function-missing" },
          ],
        },
      },
    });
    render(
      <UiProvider>
        <UnplacedProbesNote header={header} />
      </UiProvider>,
    );
    const note = screen.getByRole("alert", { name: "観測しなかった定義" });
    expect(note.textContent).toContain("この観測を使う関連付けは弱くなります。");
    expect(note.textContent).toContain("kube-scheduler");
    expect(note.textContent).toContain(
      "scheduler-schedule-one（pkg.scheduleOne の入口）: 今のビルドのソースに、この関数がありません。",
    );
  });
});
