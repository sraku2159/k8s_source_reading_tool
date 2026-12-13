import { describe, expect, it } from "vitest";
import { changedRange } from "./textDiff";

describe("changedRange", () => {
  const cases: { name: string; before: string; after: string; want: ReturnType<typeof changedRange> }[] = [
    { name: "the same text", before: "abc", after: "abc", want: { start: 3, end: 3, text: "" } },
    {
      name: "a changed middle",
      before: "replicas: 3\n",
      after: "replicas: 15\n",
      want: { start: 10, end: 11, text: "15" },
    },
    { name: "an insertion", before: "ab", after: "aXb", want: { start: 1, end: 1, text: "X" } },
    { name: "a deletion", before: "aXb", after: "ab", want: { start: 1, end: 2, text: "" } },
    { name: "a repeated letter", before: "aa", after: "aaa", want: { start: 2, end: 2, text: "a" } },
    { name: "an empty before", before: "", after: "abc", want: { start: 0, end: 0, text: "abc" } },
    { name: "an empty after", before: "abc", after: "", want: { start: 0, end: 3, text: "" } },
    {
      name: "a changed emoji with the same high surrogate",
      before: "a😀b",
      after: "a😁b",
      want: { start: 1, end: 3, text: "😁" },
    },
    {
      name: "a changed emoji with the same low surrogate",
      before: "a\u{1F300}b",
      after: "a\u{1F700}b",
      want: { start: 1, end: 3, text: "\u{1F700}" },
    },
  ];
  for (const c of cases) {
    it(`replaces only what changed for ${c.name}`, () => {
      const got = changedRange(c.before, c.after);
      expect(got).toEqual(c.want);
      expect(c.before.slice(0, got.start) + got.text + c.before.slice(got.end)).toBe(c.after);
    });
  }
});
