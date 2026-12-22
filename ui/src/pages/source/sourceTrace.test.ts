import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { OpenSourceResponseSchema, type TraceSourceSchema } from "../../gen/ui/v1/ui_pb";
import { sourceNotices, whyNotEditable } from "./sourceTrace";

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
    expect(texts({ match: "different", currentCommit: commit, currentEdit: "e2" })[0]).toContain(
      "コミットは同じで、書き換えた中身が違います",
    );
  });

  it("warns when the source of the trace is unknown, or its files were removed", () => {
    const notices = sourceNotices("etcd", page({ match: "unknown", removed: true, ref: "v3.6.8" }));
    expect(notices.map((n) => n.warn)).toEqual([true, true]);
    expect(notices[0]?.text).toContain("etcd をどのソースで記録したかが残っていません");
    expect(notices[1]?.text).toContain("v3.6.8 で起動し直すと、ソースを取り出し直して");
  });
});

describe("whyNotEditable", () => {
  it("refuses only a commit other than the one of the last build", () => {
    expect(whyNotEditable("etcd", page())).toBeUndefined();
    expect(whyNotEditable("etcd", page({ match: "same" }))).toBeUndefined();
    expect(whyNotEditable("etcd", page({ match: "different", currentCommit: commit }))).toBeUndefined();
    expect(whyNotEditable("etcd", page({ match: "different", currentCommit: "c2" }))).toContain("書き換えられません");
  });
});
