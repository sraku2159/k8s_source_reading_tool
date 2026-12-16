import { describe, expect, it } from "vitest";
import { isChanged } from "./sourceEdit";

describe("isChanged", () => {
  it.each([
    { draft: undefined, want: false },
    { draft: "a\nb", want: false },
    { draft: "a\nc", want: true },
    { draft: "", want: true },
  ])("is $want for the draft $draft of a\\nb", ({ draft, want }) => {
    expect(isChanged("a\nb", draft)).toBe(want);
  });
});
