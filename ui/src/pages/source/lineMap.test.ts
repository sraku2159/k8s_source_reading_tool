import { describe, expect, it } from "vitest";
import { lineMap } from "./lineMap";

const lines = (...l: string[]) => l.map((s) => `${s}\n`).join("");
const forward = (before: string, after: string, n: number) =>
  Array.from({ length: n }, (_, i) => lineMap(before, after).forward(i + 1));
const backward = (before: string, after: string, n: number) =>
  Array.from({ length: n }, (_, i) => lineMap(before, after).backward(i + 1));

describe("lineMap", () => {
  it("keeps every line when the contents are the same", () => {
    const map = lineMap(lines("a", "b"), lines("a", "b"));
    expect(map.same).toBe(true);
    expect([map.forward(2), map.backward(2)]).toEqual([2, 2]);
  });

  it("moves the lines after added lines, and gives the added lines no counterpart", () => {
    const before = lines("a", "b", "c");
    const after = lines("a", "x", "y", "b", "c");
    expect(lineMap(before, after).same).toBe(false);
    expect(forward(before, after, 3)).toEqual([1, 4, 5]);
    expect(backward(before, after, 5)).toEqual([1, undefined, undefined, 2, 3]);
  });

  it("gives removed and changed lines no counterpart", () => {
    const before = lines("a", "b", "c", "d", "e");
    const after = lines("a", "c", "D", "e");
    expect(forward(before, after, 5)).toEqual([1, undefined, 2, undefined, 4]);
    expect(backward(before, after, 4)).toEqual([1, 3, undefined, 5]);
  });

  it("matches lines between two separate changes", () => {
    const before = lines("a", "b", "c", "d", "e");
    const after = lines("a", "B", "c", "x", "D", "e");
    expect(forward(before, after, 5)).toEqual([1, undefined, 3, undefined, 6]);
    expect(backward(before, after, 6)).toEqual([1, undefined, 3, undefined, undefined, 5]);
  });

  it("does not join the same text in different functions", () => {
    const before = lines("func New() error {", "\tx()", "\treturn err", "}", "func B() {", "\tb()", "}");
    const after = lines("func Old() error {", "\ty()", "\treturn err", "}", "// B", "func B(n int) {", "\tb()", "}");
    expect(forward(before, after, 7)).toEqual([undefined, undefined, undefined, undefined, undefined, 7, 8]);
    expect(backward(before, after, 3)).toEqual([undefined, undefined, undefined]);
  });

  it("keeps the unchanged lines between two edits of a large file", () => {
    const body = Array.from({ length: 6000 }, (_, i) => (i % 3 === 0 ? "\treturn err" : `\tx${i}()`));
    const before = lines("func F() error {", ...body);
    const after = lines("func F() error {", "\tadded()", ...body.with(10, "\tedited()").with(5001, "\tedited()"));
    const map = lineMap(before, after);
    expect([3000, 3001, 3002].map(map.forward)).toEqual([3001, 3002, 3003]);
    expect([3001, 3002, 3003].map(map.backward)).toEqual([3000, 3001, 3002]);
    expect([map.forward(12), map.backward(13)]).toEqual([undefined, undefined]);
  });

  it("gives no counterpart outside the file", () => {
    const map = lineMap(lines("a"), lines("a", "b"));
    expect([map.forward(0), map.forward(2), map.backward(3)]).toEqual([undefined, undefined, undefined]);
  });
});
