import { describe, expect, it } from "vitest";
import { docLinkTarget, isWebLink, parseInline, parseMarkdown, splitByName } from "./markdown";

describe("parseInline", () => {
  it("コード、リンク、強調に分け、閉じていない記号はそのまま文字にする", () => {
    expect(
      parseInline("Use `kubectl get <pod>` and [Pods](docs:a.md#x), **bold** *em* _em_ snake_case * star"),
    ).toEqual([
      { type: "text", text: "Use " },
      { type: "code", text: "kubectl get <pod>" },
      { type: "text", text: " and " },
      { type: "link", href: "docs:a.md#x", children: [{ type: "text", text: "Pods" }] },
      { type: "text", text: ", " },
      { type: "strong", children: [{ type: "text", text: "bold" }] },
      { type: "text", text: " " },
      { type: "em", children: [{ type: "text", text: "em" }] },
      { type: "text", text: " " },
      { type: "em", children: [{ type: "text", text: "em" }] },
      { type: "text", text: " snake_case * star" },
    ]);
  });

  it("リンクの中の強調と、\\ で外した記号を読む", () => {
    expect(parseInline("[**a**](https://x.example/) \\*not\\*")).toEqual([
      {
        type: "link",
        href: "https://x.example/",
        children: [{ type: "strong", children: [{ type: "text", text: "a" }] }],
      },
      { type: "text", text: " *not*" },
    ]);
  });
});

describe("parseMarkdown", () => {
  it("見出し、文、コード、引用、横線を分ける", () => {
    expect(
      parseMarkdown("## Title\n\nA line\ncontinues.\n\n```yaml\nkind: Pod\n```\n> **Note:**\n> quoted\n\n---\n"),
    ).toEqual([
      { type: "heading", level: 2, id: "title", children: [{ type: "text", text: "Title" }] },
      { type: "paragraph", children: [{ type: "text", text: "A line continues." }] },
      { type: "code", lang: "yaml", text: "kind: Pod" },
      {
        type: "quote",
        blocks: [
          {
            type: "paragraph",
            children: [
              { type: "strong", children: [{ type: "text", text: "Note:" }] },
              { type: "text", text: " quoted" },
            ],
          },
        ],
      },
      { type: "rule" },
    ]);
  });

  it("入れ子のリストと、項目の中のコードを読む", () => {
    const blocks = parseMarkdown("- one\n  - inner\n- two\n\n  more\n\n  ```shell\n  ls\n  ```\n\n  after\n1. first\n");
    expect(blocks).toEqual([
      {
        type: "list",
        ordered: false,
        items: [
          [
            { type: "paragraph", children: [{ type: "text", text: "one" }] },
            {
              type: "list",
              ordered: false,
              items: [[{ type: "paragraph", children: [{ type: "text", text: "inner" }] }]],
            },
          ],
          [
            { type: "paragraph", children: [{ type: "text", text: "two" }] },
            { type: "paragraph", children: [{ type: "text", text: "more" }] },
            { type: "code", lang: "shell", text: "ls" },
            { type: "paragraph", children: [{ type: "text", text: "after" }] },
          ],
        ],
      },
      { type: "list", ordered: true, items: [[{ type: "paragraph", children: [{ type: "text", text: "first" }] }]] },
    ]);
  });

  it("表を読む（` の中の | では分けない）", () => {
    expect(parseMarkdown("| Name | Value |\n|---|:---:|\n| `a|b` | 1 |\n")).toEqual([
      {
        type: "table",
        header: [[{ type: "text", text: "Name" }], [{ type: "text", text: "Value" }]],
        rows: [[[{ type: "code", text: "a|b" }], [{ type: "text", text: "1" }]]],
      },
    ]);
  });
});

describe("見出しの id", () => {
  it("末尾の {#id} を使い、なければ Hugo と同じ形にする", () => {
    expect(parseMarkdown("## Pod {#Pod}\n### What's `next` here?\n")).toEqual([
      { type: "heading", level: 2, id: "Pod", children: [{ type: "text", text: "Pod" }] },
      {
        type: "heading",
        level: 3,
        id: "whats-next-here",
        children: [
          { type: "text", text: "What's " },
          { type: "code", text: "next" },
          { type: "text", text: " here?" },
        ],
      },
    ]);
  });
});

describe("docLinkTarget と isWebLink", () => {
  it("docs: のリンクはページのパスと見出しに分け、http と https だけを外のサイトのリンクにする", () => {
    expect(docLinkTarget("docs:content/en/docs/a.md#b")).toEqual({ path: "content/en/docs/a.md", fragment: "b" });
    expect(docLinkTarget("docs:content/en/docs/a.md")).toEqual({ path: "content/en/docs/a.md", fragment: "" });
    expect(docLinkTarget("https://kubernetes.io/")).toBeUndefined();
    expect(isWebLink("https://kubernetes.io/")).toBe(true);
    expect(isWebLink("javascript:alert(1)")).toBe(false);
    expect(isWebLink("mailto:a@example.com")).toBe(false);
  });
});

describe("splitByName", () => {
  it("名前が出てくるところで分ける", () => {
    expect(splitByName("A Pod and Pods", "Pod")).toEqual([
      { text: "A ", match: false },
      { text: "Pod", match: true },
      { text: " and ", match: false },
      { text: "Pod", match: true },
      { text: "s", match: false },
    ]);
    expect(splitByName("none", "")).toEqual([{ text: "none", match: false }]);
  });
});
