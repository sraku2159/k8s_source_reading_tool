import { describe, expect, it } from "vitest";
import { SourceTokenKind } from "../../gen/ui/v1/ui_pb";
import {
  colorParts,
  coloredTokens,
  decodeSourceTokens,
  monacoSemanticData,
  semanticLegend,
  spansByLine,
  utf16Index,
  type SourceTokenSpan,
} from "./sourceTokens";

const span = (line: number, column: number, length: number, kind: SourceTokenSpan["kind"]): SourceTokenSpan => ({
  line,
  column,
  length,
  kind,
});

describe("decodeSourceTokens", () => {
  it("reads four numbers per token and drops unknown kinds and a cut last token", () => {
    const data = [
      1,
      1,
      7,
      SourceTokenKind.KEYWORD,
      3,
      6,
      4,
      SourceTokenKind.LOCAL_VARIABLE,
      3,
      12,
      1,
      SourceTokenKind.UNSPECIFIED,
      3,
      14,
      2,
      99,
      4,
      0,
      1,
      SourceTokenKind.FIELD, // 列が 0 の語は落とす
      5,
      1,
    ];
    expect(decodeSourceTokens(data)).toEqual([span(1, 1, 7, "keyword"), span(3, 6, 4, "localVariable")]);
  });

  it("knows every kind of the proto", () => {
    const kinds = Object.values(SourceTokenKind).filter(
      (k): k is SourceTokenKind => typeof k === "number" && k !== SourceTokenKind.UNSPECIFIED,
    );
    const decoded = decodeSourceTokens(kinds.flatMap((k, i) => [i + 1, 1, 1, k]));
    expect(decoded.map((s) => s.kind)).toEqual(semanticLegend.tokenTypes);
  });
});

describe("utf16Index", () => {
  // 「挨拶」は UTF-8 で6バイト、UTF-16 で2つ。🙂 は UTF-8 で4バイト、UTF-16 で2つ。
  const text = "x 挨拶 🙂y";
  it.each([
    [1, 0],
    [3, 2],
    [6, 3],
    [9, 4],
    [10, 5],
    [14, 7],
    [15, 8],
  ])("byte column %i is the UTF-16 index %i", (column, index) => {
    expect(utf16Index(text, column)).toBe(index);
  });
  it.each([0, 4, 12, 16])("byte column %i is not at a character", (column) => {
    expect(utf16Index(text, column)).toBeUndefined();
  });
});

describe("colorParts", () => {
  it("splits a line by the tokens and leaves the rest without a color", () => {
    const text = '\tname := "挨拶" // x';
    expect(
      colorParts(text, [span(1, 2, 4, "localVariable"), span(1, 10, 8, "string"), span(1, 19, 4, "comment")]),
    ).toEqual([
      { text: "\t", column: 1, kind: undefined },
      { text: "name", column: 2, kind: "localVariable" },
      { text: " := ", column: 6, kind: undefined },
      { text: '"挨拶"', column: 10, kind: "string" },
      { text: " ", column: 18, kind: undefined },
      { text: "// x", column: 19, kind: "comment" },
    ]);
  });

  it("skips tokens outside the line, inside a character and overlapping the previous one", () => {
    const text = "a 挨拶";
    expect(
      colorParts(text, [
        span(1, 1, 1, "localVariable"),
        span(1, 1, 1, "type"),
        span(1, 4, 1, "type"),
        span(1, 9, 2, "type"),
      ]),
    ).toEqual([
      { text: "a", column: 1, kind: "localVariable" },
      { text: " 挨拶", column: 2, kind: undefined },
    ]);
  });

  it("returns the whole line without tokens", () => {
    expect(colorParts("x := 1", [])).toEqual([{ text: "x := 1", column: 1, kind: undefined }]);
    expect(colorParts("", [])).toEqual([]);
  });
});

describe("coloredTokens", () => {
  it("keeps identifiers selectable with byte columns from the line start and adds their colors", () => {
    const text = '"挨拶" + dc.name';
    expect(
      coloredTokens(text, [span(1, 1, 8, "string"), span(1, 12, 2, "parameter"), span(1, 15, 4, "field")]),
    ).toEqual([
      { kind: "text", text: '"挨拶"', color: "string" },
      { kind: "text", text: " + ", color: undefined },
      { kind: "ident", text: "dc", column: 12, color: "parameter" },
      { kind: "text", text: ".", color: undefined },
      { kind: "ident", text: "name", column: 15, color: "field" },
    ]);
  });

  it("still finds identifiers inside a comment", () => {
    expect(coloredTokens("// see Foo", [span(1, 1, 10, "comment")])).toEqual([
      { kind: "text", text: "// ", color: "comment" },
      { kind: "ident", text: "see", column: 4, color: "comment" },
      { kind: "text", text: " ", color: "comment" },
      { kind: "ident", text: "Foo", column: 8, color: "comment" },
    ]);
  });
});

describe("spansByLine", () => {
  it("groups the tokens by line in order", () => {
    const spans = [span(1, 1, 1, "keyword"), span(3, 1, 1, "type"), span(3, 3, 1, "field")];
    const byLine = spansByLine(spans);
    expect(byLine.get(1)).toEqual([spans[0]]);
    expect(byLine.get(3)).toEqual([spans[1], spans[2]]);
    expect(byLine.get(2)).toBeUndefined();
  });
});

describe("monacoSemanticData", () => {
  it("encodes tokens relative to the previous one in UTF-16 with the legend's numbers", () => {
    const lines = ["package a", "", 'var 挨拶 = f("x")'];
    const data = monacoSemanticData(
      [
        span(1, 1, 7, "keyword"),
        span(1, 9, 1, "package"),
        span(3, 1, 3, "keyword"),
        span(3, 5, 6, "packageVariable"),
        span(3, 14, 1, "function"),
        span(3, 16, 3, "string"),
        span(9, 1, 1, "keyword"), // ない行
      ],
      lines,
    );
    const kind = (k: SourceTokenSpan["kind"]) => semanticLegend.tokenTypes.indexOf(k);
    expect(data).toEqual([
      0,
      0,
      7,
      kind("keyword"),
      0,
      0,
      8,
      1,
      kind("package"),
      0,
      2,
      0,
      3,
      kind("keyword"),
      0,
      0,
      4,
      2,
      kind("packageVariable"),
      0,
      0,
      5,
      1,
      kind("function"),
      0,
      0,
      2,
      3,
      kind("string"),
      0,
    ]);
  });
});
