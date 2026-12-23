import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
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
    expect(describeSnapshotError("スナップショットの取得", err)).toBe(
      "スナップショットの取得に失敗しました。コンポーネントごとのコンテナを使って起動していないか、動いているコンポーネントがありません。スナップショットは、コンポーネントごとのコンテナで起動したクラスタでだけ取れます（failed_precondition）: snapshots are not configured",
    );
  });

  it("shows only the code and the message for other errors", () => {
    expect(describeSnapshotError("削除", new ConnectError("boom", Code.Internal))).toBe(
      "削除に失敗しました（internal）: boom",
    );
  });
});
