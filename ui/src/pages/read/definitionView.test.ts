import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { SourceLinkSchema } from "../../gen/ui/v1/ui_pb";
import {
  backDefinition,
  canGoBackDefinition,
  canGoForwardDefinition,
  currentDefinition,
  definitionAt,
  emptyHistory,
  formatDefinition,
  forwardDefinition,
  openDefinition,
  parseDefinition,
  sameDefinition,
  syncHistory,
  withDefinition,
  type DefinitionHistory,
  type DefinitionLocation,
} from "./definitionView";

const a: DefinitionLocation = { component: "kube-controller-manager", path: "pkg/controller/utils.go", line: 60 };
const b: DefinitionLocation = { component: "kube-controller-manager", path: "pkg/apis/types.go", line: 12 };
const c: DefinitionLocation = { component: "kube-apiserver", path: "staging/src/k8s.io/api/core/v1/types.go", line: 1 };

describe("formatDefinition and parseDefinition", () => {
  it("round-trips a location, also through URLSearchParams", () => {
    expect(formatDefinition(a)).toBe("kube-controller-manager:pkg/controller/utils.go:60");
    expect(parseDefinition(formatDefinition(a))).toEqual(a);
    const query = new URLSearchParams({ def: formatDefinition(c) }).toString();
    expect(query).toBe("def=kube-apiserver%3Astaging%2Fsrc%2Fk8s.io%2Fapi%2Fcore%2Fv1%2Ftypes.go%3A1");
    expect(parseDefinition(new URLSearchParams(query).get("def"))).toEqual(c);
  });

  it("keeps a colon in the path", () => {
    expect(parseDefinition("etcd:a:b.go:3")).toEqual({ component: "etcd", path: "a:b.go", line: 3 });
  });

  it.each([null, "", "etcd", "etcd:a.go", ":a.go:1", "etcd::1", "etcd:a.go:", "etcd:a.go:0", "etcd:a.go:-1"])(
    "ignores the malformed value %s",
    (value) => {
      expect(parseDefinition(value)).toBeUndefined();
    },
  );

  it.each(["etcd:a.go:1.5", "etcd:a.go:01", "etcd:a.go:x", "etcd:a.go:99999999999999999999"])(
    "ignores the line of %s",
    (value) => {
      expect(parseDefinition(value)).toBeUndefined();
    },
  );
});

describe("definitionAt", () => {
  it("takes the path and line of a link in the component", () => {
    const link = create(SourceLinkSchema, { position: { path: "pkg/controller/utils.go", line: 60n, column: 6n } });
    expect(definitionAt("kube-controller-manager", link)).toEqual(a);
  });

  it("leaves out a link without a path or a component, and starts at line 1", () => {
    expect(definitionAt("etcd", create(SourceLinkSchema))).toBeUndefined();
    expect(definitionAt("", create(SourceLinkSchema, { position: { path: "a.go", line: 1n } }))).toBeUndefined();
    expect(definitionAt("etcd", create(SourceLinkSchema, { position: { path: "a.go" } }))).toEqual({
      component: "etcd",
      path: "a.go",
      line: 1,
    });
  });
});

describe("withDefinition", () => {
  it("sets and deletes the definition and opens the tab, without changing the given params", () => {
    const params = new URLSearchParams("panel=steps&x=1");
    const opened = withDefinition(params, a, "definition");
    expect(opened.get("def")).toBe(formatDefinition(a));
    expect(opened.get("panel")).toBe("definition");
    expect(opened.get("x")).toBe("1");
    expect(params.toString()).toBe("panel=steps&x=1");

    const cleared = withDefinition(opened, undefined);
    expect(cleared.has("def")).toBe(false);
    expect(cleared.get("panel")).toBe("definition");
  });
});

describe("definition history", () => {
  const ids = (h: DefinitionHistory) => [h.entries.map((e) => e.path), h.index];

  it("opens definitions, goes back and forward, and drops the forward part when opening another", () => {
    expect(currentDefinition(emptyHistory)).toBeUndefined();
    const one = openDefinition(emptyHistory, a);
    const two = openDefinition(one, b);
    expect(ids(two)).toEqual([[a.path, b.path], 1]);
    expect(canGoBackDefinition(two)).toBe(true);
    expect(canGoForwardDefinition(two)).toBe(false);
    expect(forwardDefinition(two)).toBe(two);

    const back = backDefinition(two);
    expect(currentDefinition(back)).toEqual(a);
    expect(canGoBackDefinition(back)).toBe(false);
    expect(canGoForwardDefinition(back)).toBe(true);
    expect(backDefinition(back)).toBe(back);
    expect(currentDefinition(forwardDefinition(back))).toEqual(b);

    expect(ids(openDefinition(back, c))).toEqual([[a.path, c.path], 1]);
    expect(ids(two)).toEqual([[a.path, b.path], 1]); // 元の履歴は書き換えない
  });

  it("does not add the location it is already on", () => {
    const one = openDefinition(emptyHistory, a);
    expect(openDefinition(one, { ...a })).toBe(one);
  });

  it("follows the location in the URL", () => {
    const two = openDefinition(openDefinition(emptyHistory, a), b);
    expect(syncHistory(two, b)).toBe(two);
    expect(ids(syncHistory(two, a))).toEqual([[a.path, b.path], 0]);
    expect(ids(syncHistory(backDefinition(two), b))).toEqual([[a.path, b.path], 1]);
    expect(ids(syncHistory(two, c))).toEqual([[a.path, b.path, c.path], 2]);

    // URL に定義がなくなったら（ブラウザで最初まで戻ったら）、履歴は残して何も開いていない状態にし、進めば戻る。
    const none = syncHistory(backDefinition(two), undefined);
    expect(ids(none)).toEqual([[a.path, b.path], -1]);
    expect(currentDefinition(none)).toBeUndefined();
    expect(syncHistory(none, undefined)).toBe(none);
    expect(ids(syncHistory(none, a))).toEqual([[a.path, b.path], 0]);
    expect(ids(syncHistory(emptyHistory, a))).toEqual([[a.path], 0]);
  });

  it("compares the component, the path and the line", () => {
    expect(sameDefinition(a, { ...a })).toBe(true);
    expect(sameDefinition(a, { ...a, line: 61 })).toBe(false);
    expect(sameDefinition(a, { ...a, component: "etcd" })).toBe(false);
    expect(sameDefinition(a, undefined)).toBe(false);
  });
});
