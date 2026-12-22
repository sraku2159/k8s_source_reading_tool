import { create } from "@bufbuild/protobuf";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { HeaderSchema, type Header } from "../../gen/trace/v1/trace_pb";
import { UiProvider } from "../../ui/UiProvider";
import { MissingValuesNote } from "./MissingValuesNote";

afterEach(cleanup);

function show(header: Header) {
  render(
    <UiProvider>
      <MissingValuesNote header={header} />
    </UiProvider>,
  );
}

describe("MissingValuesNote", () => {
  it("取り出さなかった値がなければ何も出さない", () => {
    show(create(HeaderSchema, { missingValues: { etcd: { values: [] } } }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("同じ理由の値を1つにまとめ、理由とどの観測の値かを出す", () => {
    const parent = {
      name: "parentGoroutine",
      expr: "runtime.curg.parentGoid",
      fact: "dwarf-field:runtime.g#parentGoid",
    };
    show(
      create(HeaderSchema, {
        missingValues: {
          "kube-scheduler": {
            values: [
              { probeId: "scheduler-bind", ...parent },
              { probeId: "scheduler-assume", ...parent },
              { probeId: "x", name: "size", expr: "x.size", fact: "dwarf-type:pkg.T" },
            ],
          },
        },
      }),
    );
    const note = screen.getByRole("alert", { name: "取り出さなかった値" });
    expect(note.textContent).toContain("kube-scheduler");
    expect(screen.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
      "ビルドに使った Go の runtime.g（goroutine の情報を持つ型）に、parentGoid がありません。（scheduler-bind の parentGoroutine、scheduler-assume の parentGoroutine）",
      "ビルドしたバイナリに、デバッグ情報の型 pkg.T がありません。（x の size）",
    ]);
  });
});
