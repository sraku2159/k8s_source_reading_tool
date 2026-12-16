import { describe, expect, it } from "vitest";
import { lineChanges, lineChangesSummary, lineMarks, noLineChanges } from "./lineChanges";

const lines = (...xs: string[]) => xs.join("\n") + "\n";

describe("lineChanges", () => {
  it("finds nothing for the same content", () => {
    expect(lineChanges(lines("a", "b"), lines("a", "b"))).toEqual(noLineChanges);
  });

  it("marks a changed line", () => {
    expect(lineChanges(lines("a", "b", "c"), lines("a", "B", "c"))).toEqual({ changed: [2], removedBefore: [] });
  });

  it("marks added lines", () => {
    expect(lineChanges(lines("a", "c"), lines("a", "b1", "b2", "c"))).toEqual({ changed: [2, 3], removedBefore: [] });
  });

  it("marks where lines were removed, once for lines removed together", () => {
    expect(lineChanges(lines("a", "b1", "b2", "c"), lines("a", "c"))).toEqual({ changed: [], removedBefore: [2] });
  });

  it("marks lines removed at the end after the last line", () => {
    expect(lineChanges(lines("a", "b"), lines("a"))).toEqual({ changed: [], removedBefore: [2] });
  });

  it("marks lines removed at the top before the first line", () => {
    expect(lineChanges(lines("x", "a"), lines("a"))).toEqual({ changed: [], removedBefore: [1] });
  });

  it("marks every line of a file the version added", () => {
    expect(lineChanges("", lines("a", "b"))).toEqual({ changed: [1, 2], removedBefore: [] });
  });

  it("finds separate changes in the middle of a file", () => {
    const original = lines("1", "2", "3", "4", "5", "6", "7");
    const current = lines("1", "two", "3", "5", "6", "6.5", "7");
    expect(lineChanges(original, current)).toEqual({ changed: [2, 6], removedBefore: [4] });
  });

  it("does not count a trailing newline as a line", () => {
    expect(lineChanges("a\nb", lines("a", "b"))).toEqual(noLineChanges);
  });
});

describe("lineMarks", () => {
  it("marks edited lines and draws a removal above the next line, or below the last line", () => {
    expect(lineMarks({ changed: [2], removedBefore: [1, 4] }, 3)).toEqual([
      { line: 2, mark: "edited" },
      { line: 1, mark: "removedBefore" },
      { line: 3, mark: "removedAfter" },
    ]);
  });
});

describe("lineChangesSummary", () => {
  it.each([
    { changes: noLineChanges, want: undefined },
    {
      changes: { changed: [1, 2], removedBefore: [] },
      want: "コミットのソースから書き換えた所に色を付けています（書き換えた行 2 行）。",
    },
    {
      changes: { changed: [1], removedBefore: [3] },
      want: "コミットのソースから書き換えた所に色を付けています（書き換えた行 1 行、行を消した所 1 か所）。",
    },
  ])("says $want", ({ changes, want }) => {
    expect(lineChangesSummary(changes)).toBe(want);
  });
});
