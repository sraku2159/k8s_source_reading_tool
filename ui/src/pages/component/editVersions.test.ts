import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import {
  SourceEditAuthor,
  SourceEditSchema,
  TraceSummarySchema,
  type SourceEdit,
  type TraceSummary,
} from "../../gen/ui/v1/ui_pb";
import {
  authorLabel,
  editedComponents,
  goalVersions,
  groupVersions,
  shortVersionId,
  sortEditsNewestFirst,
} from "./editVersions";

const kcm = "kube-controller-manager";

const edit = (id: string, ms?: number): SourceEdit =>
  create(SourceEditSchema, { id, createdAt: ms === undefined ? undefined : timestampFromMs(ms) });

const trace = (id: string, ms: number, edits: Record<string, string>): TraceSummary =>
  create(TraceSummarySchema, { id, startedAt: timestampFromMs(ms), edits });

describe("sortEditsNewestFirst", () => {
  it("puts newer versions first and versions without a time last, keeping ties in order", () => {
    const got = sortEditsNewestFirst([edit("a", 1), edit("none"), edit("b", 3), edit("c", 3), edit("d", 2)]);
    expect(got.map((e) => e.id)).toEqual(["b", "c", "d", "a", "none"]);
  });
});

describe("groupVersions", () => {
  it("puts versions with traces of the component first, newest first, with their traces newest first", () => {
    const edits = [edit("v1", 1), edit("v3", 3), edit("v2", 2), edit("v4", 4)];
    const traces = [
      trace("t1", 10, { [kcm]: "v1" }),
      trace("t2", 20, { [kcm]: "v3" }),
      trace("t3", 30, { [kcm]: "v1", "kube-apiserver": "x" }),
      // 別のコンポーネントのバージョンが同じ ID でも、このコンポーネントのバージョンのトレースとは数えない。
      trace("t4", 40, { "kube-apiserver": "v2" }),
      // 書き換えずに動いたトレース。
      trace("t5", 50, {}),
    ];
    const got = groupVersions(kcm, edits, traces);
    expect(got.traced.map((v) => [v.edit.id, v.traces.map((t) => t.id)])).toEqual([
      ["v3", ["t2"]],
      ["v1", ["t3", "t1"]],
    ]);
    expect(got.untraced.map((e) => e.id)).toEqual(["v4", "v2"]);
  });

  it("ignores traces of versions that are not in the list", () => {
    const got = groupVersions(kcm, [edit("v1", 1)], [trace("t1", 1, { [kcm]: "gone" })]);
    expect(got.traced).toEqual([]);
    expect(got.untraced.map((e) => e.id)).toEqual(["v1"]);
  });
});

describe("authorLabel", () => {
  it.each([
    [SourceEditAuthor.HUMAN, "読む画面で"],
    [SourceEditAuthor.AGENT, "エージェントが"],
    [SourceEditAuthor.UNSPECIFIED, ""],
  ])("names %s", (author, want) => {
    expect(authorLabel(author)).toBe(want);
  });
});

describe("shortVersionId", () => {
  it("keeps the first 12 characters", () => {
    expect(shortVersionId("0123456789abcdef")).toBe("0123456789ab");
  });
});

describe("goalVersions", () => {
  it("lists, per edited component, the versions the given traces ran with", () => {
    const traces = [trace("t1", 1, { [kcm]: "v1", etcd: "e1" }), trace("t2", 2, { [kcm]: "gone" })];
    const editsOf = (c: string) => (c === kcm ? [edit("v1", 1), edit("v2", 2)] : []);
    const got = goalVersions(traces, editsOf);
    expect(got.map((c) => [c.component, c.versions.map((v) => v.edit.id)])).toEqual([[kcm, ["v1"]]]);
  });
});

describe("editedComponents", () => {
  it("names each component with an edit once, in name order", () => {
    expect(editedComponents([trace("a", 1, { b: "1", a: "2" }), trace("b", 2, { a: "3" }), trace("c", 3, {})])).toEqual(
      ["a", "b"],
    );
  });
});
