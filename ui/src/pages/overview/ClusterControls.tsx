import { Code, ConnectError } from "@connectrpc/connect";
import { useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import type { ClusterProgress } from "../../gen/ui/v1/ui_pb";

/** クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC。 */
type Operation = { label: string; name: string; call: (cluster: ClusterClient) => Promise<unknown> };

const operations: readonly Operation[] = [
  // 参照先の指定（pins）はまだ出さず、定義の既定で起動する。
  { label: "クラスタを起動", name: "クラスタの起動", call: (c) => c.startCluster({}) },
  { label: "クラスタを停止", name: "クラスタの停止", call: (c) => c.stopCluster({}) },
  { label: "データを初期化", name: "データの初期化", call: (c) => c.resetData({}) },
];

/** 手順の状態の表示名（ClusterProgress.status）。知らない値はそのまま出す。 */
const progressLabels: Record<string, string> = { started: "実行中", succeeded: "完了", failed: "失敗" };

/** 操作を始められなかったときの文。別の操作が進行中（aborted）なら、そのことを伝える。 */
export function describeFailure(name: string, err: unknown): string {
  const e = ConnectError.from(err);
  return e.code === Code.Aborted
    ? `${name}を始められませんでした。別の操作が進行中です。終わってからもう一度試してください。`
    : `${name}を始められませんでした: ${e.rawMessage}`;
}

/** 手順の進み具合を1行で表す（例: build（etcd）: 実行中）。 */
export function describeProgress(p: ClusterProgress): string {
  const target = p.target ? `（${p.target}）` : "";
  return `${p.step}${target}: ${progressLabels[p.status] ?? p.status}`;
}

/**
 * クラスタの起動、停止、データの初期化のボタンと、手順の進み具合。操作はすぐに返り、進み具合は
 * cluster-progress のイベントで届くので、届いた最新の手順を出す。
 */
export function ClusterControls() {
  const { cluster } = useApi();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [progress, setProgress] = useState<ClusterProgress>();
  useEvents("cluster-progress", setProgress);

  const run = (op: Operation) => {
    setPending(true);
    setFailure(undefined);
    op.call(cluster).then(
      () => setPending(false),
      (err: unknown) => {
        setPending(false);
        setFailure(describeFailure(op.name, err));
      },
    );
  };

  return (
    <section aria-label="クラスタの操作">
      {operations.map((op) => (
        <button key={op.label} type="button" disabled={pending} onClick={() => run(op)}>
          {op.label}
        </button>
      ))}
      {failure ? <p role="alert">{failure}</p> : null}
      {progress ? (
        <>
          <p aria-label="手順">{describeProgress(progress)}</p>
          {progress.status === "failed" ? (
            <p role="alert" aria-label="手順の失敗">
              {progress.step} に失敗しました: {progress.error}
            </p>
          ) : null}
        </>
      ) : null}
    </section>
  );
}
