import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { BreakpointSchema, BreakpointStoppedSchema, type Breakpoint } from "../../gen/ui/v1/ui_pb";
import { lineMap } from "../source/lineMap";
import { splitLines } from "../source/source";
import { breakpointMarks, shiftedLines, toggleAction, withWorking, type ShownFile } from "./lineBreakpoints";

const path = "pkg/controller/deployment/sync.go";
const built = ["package deployment", "", "func Sync() {", "\ta()", "\tb()", "}", ""].join("\n");
/** built の前に1行足し、b() の行を書き換えた中身。a() は 5 行目になる。 */
const edited = ["// edited", "package deployment", "", "func Sync() {", "\ta()", "\tc()", "}", ""].join("\n");

const shown = (content: string): ShownFile => ({
  component: "etcd",
  path,
  built: splitLines(built),
  map: lineMap(built, content),
});
type Location = { file: string; line: bigint } | { function: string };
/** etcd のブレークポイント。位置を渡さなければ、path の 4 行目（a()）に置いたもの。 */
const bp = (
  id: string,
  {
    location = { file: path, line: 4n },
    ...rest
  }: { location?: Location } & Partial<Pick<Breakpoint, "component" | "state" | "overlaps" | "error" | "reason">> = {},
) => create(BreakpointSchema, { id, component: "etcd", state: "set", ...rest, location });
const byFunction = { location: { function: "example.com/pkg/controller/deployment.Sync" } };
const overlaps = ["p1"];
const stopAt = (breakpointId: string) => create(BreakpointStoppedSchema, { component: "etcd", breakpointId });

describe("breakpointMarks", () => {
  it("shows the breakpoints of this component and file, in the order of the lines", () => {
    const marks = breakpointMarks(
      shown(built),
      [
        bp("b1", { location: { file: path, line: 5n } }),
        bp("b2", byFunction),
        bp("b3", { location: { file: `/src/kubernetes/${path}`, line: 4n } }),
        bp("b4", { component: "kube-scheduler" }),
        bp("b5", { location: { file: "pkg/controller/deployment/other.go", line: 4n } }),
      ],
      undefined,
    );
    expect(marks.map((m) => [m.line, m.kind, m.ids])).toEqual([
      [3, "set", ["b2"]],
      [4, "set", ["b3"]],
      [5, "set", ["b1"]],
    ]);
  });

  it("moves to the shown line with the same content, and leaves out the changed lines", () => {
    const marks = breakpointMarks(
      shown(edited),
      [bp("b1"), bp("b2", { location: { file: path, line: 5n } })],
      undefined,
    );
    expect(marks.map((m) => [m.line, m.builtLine])).toEqual([[5, 4]]);
  });

  it.each([
    ["pending", { state: "pending" }, undefined, "動いていない"],
    ["failed", { state: "failed", reason: "line-not-in-binary", error: "no code" }, undefined, "バイナリにありません"],
    ["no-stop", { overlaps }, undefined, "止まりません"],
    ["stopped", {}, stopAt("b1"), "ここで止まっています"],
  ])("says %s", (kind, init, stop, text) => {
    const [mark] = breakpointMarks(shown(built), [bp("b1", init)], stop);
    expect(mark?.kind).toBe(kind);
    expect(mark?.text).toContain(text);
  });

  it("joins the breakpoints on one line, showing the one that matters most", () => {
    const marks = breakpointMarks(
      shown(built),
      [bp("b1", { location: { file: path, line: 3n } }), bp("b2", byFunction)],
      stopAt("b2"),
    );
    expect(marks.map((m) => [m.kind, m.ids])).toEqual([["stopped", ["b1", "b2"]]]);
  });
});

describe("withWorking", () => {
  it("replaces the mark of the line that is being changed", () => {
    const marks = breakpointMarks(shown(built), [bp("b1"), bp("b2", byFunction)], undefined);
    expect(withWorking(marks, 4).map((m) => [m.line, m.kind])).toEqual([
      [3, "set"],
      [4, "working"],
    ]);
  });
});

describe("toggleAction", () => {
  const press = (content: string, line: number, marks = breakpointMarks(shown(content), [], undefined)) =>
    toggleAction(shown(content), marks, line, splitLines(content)[line - 1] ?? "");

  it("places on the built line with the same content", () => {
    expect(press(edited, 5)).toMatchObject({ type: "place", builtLine: 4, location: { file: path, line: 4n } });
  });

  it("clears every breakpoint on the line", () => {
    const marks = breakpointMarks(
      shown(built),
      [bp("b1", { location: { file: path, line: 3n } }), bp("b2", byFunction)],
      undefined,
    );
    expect(press(built, 3, marks)).toEqual({ type: "clear", ids: ["b1", "b2"] });
  });

  it.each([
    ["a blank line", built, 2, "空行とコメントの行"],
    ["a comment", edited, 1, "空行とコメントの行"],
    ["a line that is not in the build", edited, 6, "同じ関数に、この行と同じ中身の行が見つからない"],
  ])("refuses %s with the reason", (_, content, line, reason) => {
    const action = press(content, line);
    expect(action.type === "refuse" && action.reason).toContain(reason);
  });
});

describe("shiftedLines", () => {
  it("lists the lines that will point elsewhere after a rebuild, without the ones placed by function", () => {
    const placed = [bp("b1"), bp("b2"), bp("b3", byFunction), bp("b4", { component: "kube-scheduler" })];
    expect(shiftedLines(shown(edited), placed)).toEqual([4]);
    expect(shiftedLines(shown(built), placed)).toEqual([]);
  });

  it("does not list a line whose content was changed in place, but lists a removed one", () => {
    expect(shiftedLines(shown(built.replace("a()", "z()")), [bp("b1")])).toEqual([]);
    expect(shiftedLines(shown(built.replace("\ta()\n", "")), [bp("b1")])).toEqual([4]);
  });
});
