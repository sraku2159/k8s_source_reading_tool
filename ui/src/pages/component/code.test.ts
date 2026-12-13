import { describe, expect, it } from "vitest";
import { codeSearch, dirCrumbs, joinPath, normalizePath, parentDir, parseLine } from "./code";

describe("code page paths", () => {
  it("joins, splits and normalizes repository paths", () => {
    expect(joinPath("", "pkg")).toBe("pkg");
    expect(joinPath("pkg/controller", "doc.go")).toBe("pkg/controller/doc.go");
    expect(parentDir("pkg/controller/doc.go")).toBe("pkg/controller");
    expect(parentDir("go.mod")).toBe("");
    expect(normalizePath("  /pkg/controller/ ")).toBe("pkg/controller");
  });

  it("lists the crumbs from the repository root", () => {
    expect(dirCrumbs("")).toEqual([{ name: "リポジトリの直下", path: "" }]);
    expect(dirCrumbs("pkg/controller")).toEqual([
      { name: "リポジトリの直下", path: "" },
      { name: "pkg", path: "pkg" },
      { name: "controller", path: "pkg/controller" },
    ]);
  });

  it("keeps the place in the search part", () => {
    expect(codeSearch("")).toBe("");
    expect(codeSearch("pkg")).toBe("?dir=pkg");
    expect(codeSearch("pkg", "pkg/a.go")).toBe("?dir=pkg&file=pkg%2Fa.go");
    expect(codeSearch("", "go.mod", 7)).toBe("?file=go.mod&line=7");
    expect(parseLine("12")).toBe(12);
    expect(parseLine(null)).toBe(1);
    expect(parseLine("0")).toBe(1);
    expect(parseLine("x")).toBe(1);
  });
});
