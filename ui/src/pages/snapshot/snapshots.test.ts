import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { domainErrorHeader } from "../../api/failure";
import { SnapshotSchema } from "../../gen/ui/v1/ui_pb";
import { describeSnapshotError, snapshotsUrl, totalSize } from "./snapshots";

describe("totalSize", () => {
  it("adds up the sizes of the dumps", () => {
    const s = create(SnapshotSchema, {
      dumps: [
        { component: "etcd", size: 100n, diskUsage: 10n },
        { component: "kube-apiserver", size: 200n, diskUsage: 20n },
      ],
    });
    expect(totalSize(s)).toEqual({ size: 300n, diskUsage: 30n });
  });
});

describe("snapshotsUrl", () => {
  it("points at the row of the snapshot", () => {
    expect(snapshotsUrl()).toBe("/snapshots");
    expect(snapshotsUrl("s1")).toBe("/snapshots#snapshot-s1");
  });
});

describe("describeSnapshotError", () => {
  it("explains when the cluster was not started in boxes", () => {
    const err = new ConnectError("snapshots are not configured", Code.FailedPrecondition);
    expect(describeSnapshotError("スナップショットの取得", err)).toEqual({
      text: "スナップショットの取得に失敗しました。コンポーネントごとのコンテナを使って起動していないか、動いているコンポーネントがありません。スナップショットは、コンポーネントごとのコンテナで起動したクラスタでだけ取れます。",
      detail: "[failed_precondition] snapshots are not configured",
    });
  });

  it("tells to remove the breakpoints when the debugger cannot dump", () => {
    const err = new ConnectError("dump etcd: a debugger is attached", Code.FailedPrecondition, {
      [domainErrorHeader]: "debugger-attached",
    });
    const { text, detail } = describeSnapshotError("スナップショットの取得", err);
    expect(text).toContain("ブレークポイントをすべて外してから、取り直してください");
    expect(text).not.toContain("コンテナを使って起動していない");
    expect(detail).toBe("[failed_precondition] dump etcd: a debugger is attached");
  });

  it("asks to see the original error for other errors", () => {
    expect(describeSnapshotError("削除", new ConnectError("boom", Code.Internal))).toEqual({
      text: "削除に失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "[internal] boom",
    });
  });
});
