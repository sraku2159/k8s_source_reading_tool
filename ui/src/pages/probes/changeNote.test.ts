import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ProbeChangeSchema } from "../../gen/ui/v1/ui_pb";
import { changeNote } from "./changeNote";

describe("changeNote", () => {
  it("is empty when every change reached the recording", () => {
    expect(changeNote(undefined)).toBeUndefined();
    expect(changeNote(create(ProbeChangeSchema))).toBeUndefined();
  });

  it("tells why a probe is not observed in Japanese, and keeps the original error as the detail", () => {
    const note = changeNote(
      create(ProbeChangeSchema, {
        notApplied: 'set probe: ebpf: probe "mine": no variable kye is visible here',
        unplaced: [
          {
            id: "mine",
            function: "pkg.f",
            point: "entry",
            reason: "rejected",
            cause: "variable-missing",
            variables: ["kye"],
            detail: "no variable kye",
          },
        ],
        missingValues: [{ probeId: "mine", name: "parent", fact: "dwarf-field:runtime.g#parentGoid" }],
      }),
    );
    expect(note?.unplaced).toEqual([
      {
        id: "mine",
        where: "pkg.f の入口",
        reason:
          "条件か取り出す値の式が読む kye が、この位置で見えません。名前の書き間違いか、まだ値の入っていない変数です（関数の入口で読めるのは引数だけです）。",
        detail: "",
      },
    ]);
    expect(note?.missing[0]?.values).toEqual(["mine の parent"]);
    expect(note?.otherFailure).toBe(false);
    expect(note?.detail).toContain("no variable kye is visible here");
  });

  it("tells a failure that is not about a probe", () => {
    expect(changeNote(create(ProbeChangeSchema, { notApplied: "agent unreachable" }))).toEqual({
      unplaced: [],
      missing: [],
      otherFailure: true,
      detail: "agent unreachable",
    });
  });
});
