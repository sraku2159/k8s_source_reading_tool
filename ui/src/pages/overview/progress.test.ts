import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ClusterProgressSchema } from "../../gen/ui/v1/ui_pb";
import { describeProgress, describeProgressFailure } from "./progress";

const p = (init: Parameters<typeof create<typeof ClusterProgressSchema>>[1]) => create(ClusterProgressSchema, init);

describe("describeProgress", () => {
  it.each([
    [{ step: "reset-data", target: "kube-proxy", status: "succeeded" }, "データの初期化（kube-proxy）: 完了"],
    [{ step: "start", status: "succeeded" }, "クラスタの起動: 完了"],
    [{ step: "record", target: "etcd", status: "failed" }, "起動の記録（etcd）: 失敗"],
    [{ step: "new-step", target: "etcd", status: "paused" }, "new-step（etcd）: paused"],
  ])("%j is %s", (init, want) => expect(describeProgress(p(init))).toBe(want));
});

describe("describeProgressFailure", () => {
  it("says what to do for the failures it knows", () => {
    expect(describeProgressFailure(p({ step: "start", errorKind: "source-unreachable" }))).toMatch(
      /^クラスタの起動に失敗しました。ソースを取り出すリポジトリ（GitHub など）につながらないか、断られました。/,
    );
    expect(describeProgressFailure(p({ step: "stop", target: "etcd", errorKind: "unfinished-stop" }))).toMatch(
      /^etcd の停止に失敗しました。停止が完了しないコンポーネントがあります。/,
    );
  });

  it("points to the original error otherwise", () => {
    expect(describeProgressFailure(p({ step: "build", target: "etcd" }))).toBe(
      "etcd のビルドに失敗しました。原因は「元のエラーを見る」で確かめてください。",
    );
  });
});
