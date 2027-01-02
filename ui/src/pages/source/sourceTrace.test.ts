import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { OpenSourceResponseSchema, type TraceSourceSchema } from "../../gen/ui/v1/ui_pb";
import { sourceNotices, whyNoNavigation, whyNotEditable } from "./sourceTrace";

const commit = "0123456789abcdef";
const page = (traceSource?: MessageInitShape<typeof TraceSourceSchema>) =>
  create(OpenSourceResponseSchema, { commit, traceSource });
const texts = (traceSource?: MessageInitShape<typeof TraceSourceSchema>) =>
  sourceNotices("kube-apiserver", page(traceSource)).map((n) => n.text);

describe("sourceNotices", () => {
  it("says nothing outside a trace, and when the last build is the same source", () => {
    expect(texts()).toEqual([]);
    expect(texts({ match: "same", ref: "v1.36.0" })).toEqual([]);
  });

  it("names the source of the trace and of the last build when they differ", () => {
    const current = { currentRef: "v1.34.0", currentCommit: "fedcba9876543210" };
    expect(texts({ match: "different", ref: "v1.36.0", ...current })).toEqual([
      "このトレースを記録したときのソース（v1.36.0、コミット 0123456789ab）で開いています。最後にビルドした kube-apiserver は、違うソース（v1.34.0、コミット fedcba987654）です。",
    ]);
    expect(texts({ match: "different" })[0]).toContain("まだビルドしていません");
  });

  it("warns when the source of the trace is unknown, or its files were removed", () => {
    const notices = sourceNotices("etcd", page({ match: "unknown", navigation: "removed", ref: "v3.6.8" }));
    expect(notices.map((n) => n.warn)).toEqual([true, true]);
    expect(notices[0]?.text).toContain("etcd をどのソースで記録したかが残っていません");
    expect(notices[1]?.text).toContain("コミット 0123456789ab で起動し直すと、ソースを取り出し直して");
  });
});

describe("a library file opened from a trace", () => {
  it("tells only what blocks the navigation", () => {
    const library = { module: "google.golang.org/grpc", version: "v1.81.1", path: "server.go" };
    const open = (traceSource: MessageInitShape<typeof TraceSourceSchema>) =>
      sourceNotices("etcd", create(OpenSourceResponseSchema, { commit, traceSource, library })).map((n) => n.text);
    expect(open({ match: "different", ref: "v3.7.3" })).toEqual([]);
    const blocked = open({ match: "different", navigation: "removed" });
    expect(blocked).toHaveLength(1);
    expect(blocked[0]).not.toContain("git の履歴");
  });
});

describe("whyNoNavigation", () => {
  it("gives the reason only when the backend blocks it", () => {
    expect(whyNoNavigation(page())).toBeUndefined();
    expect(whyNoNavigation(page({ match: "different" }))).toBeUndefined();
    expect(whyNoNavigation(page({ navigation: "removed" }))).toContain("消されている");
    expect(whyNoNavigation(page({ navigation: "work-tree" }))).toContain("作業ツリーの中身");
    expect(whyNoNavigation(page({ navigation: "later" }))).toContain("使えません");
  });
});

// コミットが同じときの違い。組は、本物の TraceReadings が、記録したソース → 最後のビルドのソースごとに返すもの（internal/core/usecase/
// tracesource.go）。作業ツリーには参照先の指定（ref、currentRef）がない。
describe("a trace at the commit of the last build", () => {
  const fetched = { ref: "v1.36.0", currentRef: "v1.36.0" };
  const builtWorkTree = { ref: "v1.36.0", currentRef: "" };
  const workTree = { ref: "", navigation: "work-tree" };
  const edited = "コミットは同じで、そのあとの書き換えが入っています。";
  const uncommitted = "コミットしていない変更が違います。";
  const handTree = "コミットは同じですが、手元の作業ツリーです。";
  it.each<[string, MessageInitShape<typeof TraceSourceSchema>, string, boolean]>([
    ["取り出したソース → 書き換え", { ...fetched, currentEdit: "e1" }, edited, true],
    ["書き換え → 取り出したソース", { ...fetched, edit: "e1" }, "書き換える前のソースです。", true],
    ["書き換え → 別の書き換え", { ...fetched, edit: "e1", currentEdit: "e2" }, "書き換えた中身が違います。", true],
    ["取り出したソース → 別のリポジトリ", fetched, "取り出したリポジトリだけが違います。", true],
    [
      "書き換え → 別のリポジトリに同じ書き換え",
      { ...fetched, edit: "e1", currentEdit: "e1" },
      "リポジトリだけが",
      true,
    ],
    ["取り出したソース → 作業ツリー", builtWorkTree, handTree, false],
    ["取り出したソース → 作業ツリーに書き換え", { ...builtWorkTree, currentEdit: "e1" }, handTree, false],
    ["書き換え → 作業ツリー", { ...builtWorkTree, edit: "e1" }, handTree, false],
    ["書き換え → 作業ツリーに同じ書き換え", { ...builtWorkTree, edit: "e1", currentEdit: "e1" }, handTree, false],
    ["作業ツリー → 取り出したソース", { ...workTree, currentRef: "v1.36.0" }, uncommitted, false],
    ["作業ツリー → 変更の違う作業ツリー", { ...workTree, currentRef: "" }, uncommitted, false],
  ])("%s", (_, source, text, editable) => {
    const at = { match: "different", currentCommit: commit, ...source };
    expect(texts(at)[0]).toContain(text);
    expect(whyNotEditable("etcd", page(at)) === undefined).toBe(editable);
  });
});

describe("whyNotEditable", () => {
  it("refuses a commit other than the one of the last build", () => {
    expect(whyNotEditable("etcd", page())).toBeUndefined();
    expect(whyNotEditable("etcd", page({ match: "same" }))).toBeUndefined();
    expect(whyNotEditable("etcd", page({ match: "different", currentCommit: "c2" }))).toContain("書き換えられません");
    expect(whyNotEditable("etcd", page({ match: "different" }))).toContain("まだビルドしていない");
  });
});
