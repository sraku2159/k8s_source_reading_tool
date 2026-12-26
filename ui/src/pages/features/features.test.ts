import { describe, expect, it } from "vitest";
import {
  describeReload,
  definitionErrorPlace,
  factName,
  featureInfo,
  featureStateInfo,
  missingReasons,
  type MissingFactLike,
} from "./features";

const missing = (over: Partial<MissingFactLike>): MissingFactLike => ({
  fact: "go:version",
  op: "present",
  value: "",
  state: "absent",
  actual: "",
  ...over,
});

describe("featureStateInfo", () => {
  it("tells the states apart, and a usable feature that misses something", () => {
    const label = (state: string, m: MissingFactLike[] = []) => featureStateInfo({ state, missing: m }).label;
    expect(label("usable")).toBe("使える");
    expect(label("usable", [missing({})])).toBe("一部だけ使える");
    expect(label("usable-non-default")).toBe("デフォルトでない設定で使える");
    expect(label("unusable", [missing({})])).toBe("使えない");
    expect(label("undetermined")).toBe("まだ分からない");
    expect(label("not-applicable")).toBe("対象外");
    expect(label("later")).toBe("later");
  });
});

describe("featureInfo", () => {
  it("names every feature and links to where it is used", () => {
    expect(featureInfo("probes").to?.("etcd")).toBe("/components/etcd/probes");
    expect(featureInfo("build").to?.("etcd")).toBe("/components/etcd/logs?kind=build");
    expect(featureInfo("new-feature").label).toBe("new-feature");
  });
});

describe("factName", () => {
  it("puts the kinds of facts into words and keeps unknown ones", () => {
    expect(factName("flag:--secure-port")).toBe("起動オプション --secure-port");
    expect(factName("file:server/go.mod")).toBe("ソースの server/go.mod");
    expect(factName("dwarf-field:runtime.g#goid")).toBe("デバッグ情報のフィールド runtime.g#goid");
    expect(factName("openapi:v2")).toBe("クラスタの OpenAPI v2（/openapi/v2）");
    expect(factName("openapi:swagger.json")).toBe("クラスタの OpenAPI v2（/swagger.json）");
    expect(factName("toString:x")).toBe("toString:x");
    expect(factName("other")).toBe("other");
  });
});

describe("missingReasons", () => {
  it("says what is needed and what was found", () => {
    expect(
      missingReasons([
        missing({ op: "go-at-least", value: "1.12beta0", state: "present", actual: "go1.11.5" }),
        missing({ fact: "flag:--bind-address" }),
        missing({ fact: "file:hack/lib/golang.sh", op: "contains", value: "${DBG:-}", state: "present" }),
        missing({ fact: "probes:unplaced", op: "absent", state: "present", actual: "a b" }),
        missing({ fact: "api:v1", state: "not checked" }),
        missing({ fact: "dwarf-field:runtime.g#parentGoid" }),
      ]),
    ).toEqual([
      { needs: ["ビルドに使った Go のバージョンが 1.12 以上であること"], now: "いまは go1.11.5 です" },
      {
        needs: ["起動オプション --bind-address があること"],
        now: "--help にありません（非推奨で出ないだけのこともあります）",
      },
      { needs: ["ソースの hack/lib/golang.sh に「${DBG:-}」があること"], now: "合うものがありません" },
      { needs: ["ソースに置けない観測する箇所がないこと"], now: "置けない箇所: a、b" },
      { needs: ["クラスタの API v1 があること"], now: "調べていません" },
      {
        needs: ["デバッグ情報のフィールド runtime.g#parentGoid があること"],
        now: "ビルドに使った Go の runtime.g（goroutine の情報を持つ型）に、parentGoid がありません。この値を取り出さずに記録します。",
      },
    ]);
  });

  it("groups the facts that could not be checked for the same reason", () => {
    const reasons = missingReasons([
      missing({ state: "unknown", actual: "not built yet" }),
      missing({ fact: "flag:--v", state: "unknown", actual: "no --help" }),
      missing({ fact: "flag:--w", state: "unknown", actual: "no --help" }),
    ]);
    expect(reasons.map((r) => [r.needs.length, r.now])).toEqual([
      [1, "調べられませんでした: not built yet"],
      [2, "調べられませんでした: no --help"],
    ]);
  });
});

describe("definitionErrorPlace", () => {
  it("joins what is known", () => {
    expect(definitionErrorPlace({ kind: "sources", file: "sources/a.yaml", field: "sources[0].nme" })).toBe(
      "sources/a.yaml の sources[0].nme",
    );
    expect(definitionErrorPlace({ kind: "sources", file: "", field: "" })).toBe("sources");
    expect(definitionErrorPlace({ kind: "", file: "", field: "" })).toBe("定義のディレクトリ");
  });
});

describe("describeReload", () => {
  const report = (files: Record<string, string>, errors = 0, unused = 0) => ({
    kinds: [
      {
        files: Object.entries(files).map(([path, sha256]) => ({ path, sha256 })),
        errors: Array.from({ length: errors }, () => ({})),
      },
    ],
    unused: Array.from({ length: unused }, () => ({})),
  });

  it("tells that nothing changed", () => {
    expect(describeReload(report({ "a.yaml": "1" }), report({ "a.yaml": "1" }))).toBe(
      "使っているファイル（1 件）は、前に読んだときと同じです。",
    );
  });

  it("lists the files that changed, were added and are gone", () => {
    const text = describeReload(report({ "a.yaml": "1", "b.yaml": "1" }), report({ "a.yaml": "2", "c.yaml": "1" }));
    expect(text).toBe("中身が変わったファイル: a.yaml。増えたファイル: c.yaml。なくなったファイル: b.yaml。");
  });

  it("counts the definitions that cannot be used", () => {
    expect(describeReload(report({}), report({}, 1, 2))).toContain("使えない定義が 3 件あります");
  });
});
