import { describe, expect, it } from "vitest";
import {
  canGoBack,
  currentLineSpan,
  currentLocation,
  sourceEditorOptions,
  editorReadOnly,
  editorLanguage,
  formatWrap,
  identifierAt,
  isDefinitionClick,
  loadWrap,
  middleLine,
  parseWrap,
  popLocation,
  pushLocation,
  sameSelection,
  saveWrap,
  startStack,
  wrapStorageKey,
  type WrapStorage,
} from "./sourceReading";

describe("identifierAt", () => {
  const line = "\tdeployment, err := dc.dLister.Get(name)";
  it.each([
    // Monaco の列（UTF-16、1 から）→ 識別子と、API に渡すバイトの列（1 から）
    { column: 2, name: "deployment", byte: 2 }, // 頭
    { column: 7, name: "deployment", byte: 2 }, // 中
    { column: 12, name: "deployment", byte: 2 }, // すぐ後ろ
    { column: 14, name: "err", byte: 14 },
    { column: 21, name: "dc", byte: 21 },
    { column: 24, name: "dLister", byte: 24 },
  ])("finds $name at column $column", ({ column, name, byte }) => {
    expect(identifierAt(line, 4, column)).toEqual({ line: 4, column: byte, name });
  });

  it.each([1, 13, 18, 19])("returns undefined off an identifier at column %i", (column) => {
    expect(identifierAt(line, 4, column)).toBeUndefined();
  });

  it("converts UTF-16 columns to UTF-8 byte columns after multi-byte characters", () => {
    // 「日本」は UTF-16 で 2、UTF-8 で 6。「𝔸」は UTF-16 で 2（サロゲートペア）、UTF-8 で 4。
    const text = 's := "日本𝔸" + rest';
    const column = text.indexOf("rest") + 1;
    // UTF-16 では 's := "' が 6、日本 が 2、𝔸 が 2、'" + ' が 4 → 14 の後ろ。
    expect(column).toBe(15);
    // 頭からのバイト: 's := "' は 6、日本 は 6、𝔸 は 4、'" + ' は 4 → 20 バイトの後ろ。
    expect(identifierAt(text, 1, column)).toEqual({ line: 1, column: 21, name: "rest" });
  });

  it("does not take non-ASCII letters as identifiers, as tokenize does", () => {
    expect(identifierAt("日本 := 1", 1, 1)).toBeUndefined();
  });
});

describe("location stack", () => {
  it("pushes opened locations and pops back to the first location, never past it", () => {
    const first = { file: "/src/kubernetes/pkg/a.go", line: 10 };
    const start = startStack(first);
    expect(currentLocation(start)).toEqual(first);
    expect(canGoBack(start)).toBe(false);
    expect(popLocation(start)).toEqual([first]);

    const opened = pushLocation(start, { file: "pkg/controller/utils.go", line: 60 });
    expect(currentLocation(opened)).toEqual({ file: "pkg/controller/utils.go", line: 60 });
    expect(canGoBack(opened)).toBe(true);
    expect(start).toEqual([first]); // 元の並びは書き換えない
    expect(popLocation(opened)).toEqual([first]);
  });
});

describe("isDefinitionClick", () => {
  it.each([
    { leftButton: true, metaKey: true, ctrlKey: false, want: true },
    { leftButton: true, metaKey: false, ctrlKey: true, want: true },
    { leftButton: true, metaKey: false, ctrlKey: false, want: false },
    { leftButton: false, metaKey: true, ctrlKey: false, want: false },
  ])("is $want for left=$leftButton meta=$metaKey ctrl=$ctrlKey", ({ want, ...click }) => {
    expect(isDefinitionClick(click)).toBe(want);
  });
});

describe("currentLineSpan", () => {
  it("covers the whole line, kept inside the file", () => {
    expect(currentLineSpan(590, 1000)).toEqual({
      startLineNumber: 590,
      startColumn: 1,
      endLineNumber: 590,
      endColumn: 1,
    });
    expect(currentLineSpan(1200, 1000).startLineNumber).toBe(1000);
    expect(currentLineSpan(0, 1000).startLineNumber).toBe(1);
    expect(currentLineSpan(5, 0).startLineNumber).toBe(1);
  });
});

describe("editorLanguage", () => {
  it("colors Go files only", () => {
    expect(editorLanguage("pkg/controller/deployment/deployment_controller.go")).toBe("go");
    expect(editorLanguage("/usr/local/go/src/runtime/asm_arm64.s")).toBe("plaintext");
  });
});

describe("wrap preference", () => {
  function memoryStorage(initial: Record<string, string> = {}): WrapStorage & { data: Record<string, string> } {
    const data = { ...initial };
    return {
      data,
      getItem: (key) => data[key] ?? null,
      setItem: (key, value) => {
        data[key] = value;
      },
    };
  }
  const broken: WrapStorage = {
    getItem: () => {
      throw new Error("denied");
    },
    setItem: () => {
      throw new Error("quota");
    },
  };

  it("round-trips through the stored text, defaulting to no wrap", () => {
    expect(parseWrap(formatWrap(true))).toBe(true);
    expect(parseWrap(formatWrap(false))).toBe(false);
    expect(parseWrap(null)).toBe(false);
    expect(parseWrap("yes")).toBe(false);
  });

  it("loads and saves under its key", () => {
    const storage = memoryStorage();
    expect(loadWrap(storage)).toBe(false);
    saveWrap(storage, true);
    expect(storage.data[wrapStorageKey]).toBe("on");
    expect(loadWrap(storage)).toBe(true);
  });

  it("does not wrap and keeps going when there is no storage or it fails", () => {
    expect(loadWrap(undefined)).toBe(false);
    expect(loadWrap(broken)).toBe(false);
    expect(() => saveWrap(broken, true)).not.toThrow();
    expect(() => saveWrap(undefined, true)).not.toThrow();
  });
});

describe("sameSelection", () => {
  it("compares the line and the column", () => {
    const a = { line: 3, column: 5, name: "dc" };
    expect(sameSelection(a, { ...a })).toBe(true);
    expect(sameSelection(a, { ...a, column: 6 })).toBe(false);
    expect(sameSelection(a, { ...a, line: 4 })).toBe(false);
    expect(sameSelection(undefined, a)).toBe(false);
    expect(sameSelection(undefined, undefined)).toBe(false);
  });
});

describe("middleLine", () => {
  it("finds the line in the middle of what is shown, also when some lines are folded", () => {
    expect(middleLine([{ startLineNumber: 101, endLineNumber: 131 }])).toBe(116);
    expect(
      middleLine([
        { startLineNumber: 10, endLineNumber: 12 },
        { startLineNumber: 20, endLineNumber: 30 },
      ]),
    ).toBe(20);
    expect(middleLine([])).toBeUndefined();
  });
});

describe("sourceEditorOptions", () => {
  it("shows the source read-only, without pinning the outer lines to the top", () => {
    const options = sourceEditorOptions("pkg/a.go", "monospace", 12, false, false);
    expect(options.stickyScroll).toEqual({ enabled: false });
    expect([options.readOnly, options.domReadOnly, options.ariaLabel]).toEqual([true, true, "pkg/a.go のソース"]);
  });

  it("lets the source be edited only when editing is on", () => {
    const options = sourceEditorOptions("pkg/a.go", "monospace", 12, false, true);
    expect([options.readOnly, options.domReadOnly]).toEqual([false, false]);
    expect(editorReadOnly(false)).toEqual({ readOnly: true, domReadOnly: true });
  });

  it("wraps long lines from the start when wrapping is on", () => {
    expect(sourceEditorOptions("pkg/a.go", "monospace", 12, true, false).wordWrap).toBe("on");
    expect(sourceEditorOptions("pkg/a.go", "monospace", 12, false, false).wordWrap).toBe("off");
  });
});
