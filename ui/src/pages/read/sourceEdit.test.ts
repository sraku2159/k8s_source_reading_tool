import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
  currentContent,
  discardUnsaved,
  hasUnsaved,
  saveEditNotice,
  savedAs,
  startEdit,
  withDraft,
} from "./sourceEdit";

describe("EditSession", () => {
  it("has nothing unsaved right after opening", () => {
    const s = startEdit("e1", "a\nb");
    expect(hasUnsaved(s)).toBe(false);
    expect(currentContent(s)).toBe("a\nb");
  });

  it.each([
    { draft: "a\nb", want: false },
    { draft: "a\nc", want: true },
    { draft: "", want: true },
  ])("has unsaved changes is $want for the draft $draft of a\\nb", ({ draft, want }) => {
    expect(hasUnsaved(withDraft(startEdit("", "a\nb"), draft))).toBe(want);
  });

  it("moves the base and the saved content forward on each save", () => {
    const first = savedAs(withDraft(startEdit("", "a"), "b"), "e1", "b");
    expect(first).toMatchObject({ base: "e1", saved: "b" });
    expect(hasUnsaved(first)).toBe(false);
    const second = savedAs(withDraft(first, "c"), "e2", "c");
    expect(second).toMatchObject({ base: "e2", saved: "c" });
  });

  it("goes back to the last saved content when discarding", () => {
    const saved = savedAs(withDraft(startEdit("", "a"), "b"), "e1", "b");
    const discarded = discardUnsaved(withDraft(saved, "c"));
    expect(discarded).toEqual({ base: "e1", saved: "b", shown: "b" });
    expect(hasUnsaved(discarded)).toBe(false);
  });
});

describe("saveEditNotice", () => {
  it("says why for not_found", () => {
    expect(saveEditNotice(new ConnectError("no build", Code.NotFound))).toEqual({
      text: "バージョンを残すのに失敗しました。まだビルドしていないか、もとにしたバージョンが見つかりません。",
      detail: "[not_found] no build",
    });
  });
});
