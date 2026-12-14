import { Code } from "@connectrpc/connect";
import { Alert, Button, Group, Loader, Paper, Stack, Text, Title, type ButtonProps } from "@mantine/core";
import { failureMessage } from "../../api/failure";
import { useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import type { ClusterProgress } from "../../gen/ui/v1/ui_pb";

/**
 * クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC、look はボタンの見た目。
 * データを消す初期化は、取り消せない操作なので赤くする。
 */
type Operation = {
  label: string;
  name: string;
  call: (cluster: ClusterClient) => Promise<unknown>;
  look: Pick<ButtonProps, "color" | "variant">;
};

const operations: readonly Operation[] = [
  // 参照先の指定（pins）はまだ出さず、定義のデフォルトで起動する。
  { label: "クラスタを起動", name: "クラスタの起動", call: (c) => c.startCluster({}), look: {} },
  { label: "クラスタを停止", name: "クラスタの停止", call: (c) => c.stopCluster({}), look: { variant: "default" } },
  {
    label: "データを初期化",
    name: "データの初期化",
    call: (c) => c.resetData({}),
    look: { color: "danger", variant: "light" },
  },
];

/** 手順の状態の表示名（ClusterProgress.status）。知らない値はそのまま出す。 */
const progressLabels: Record<string, string> = { started: "実行中", succeeded: "完了", failed: "失敗" };

/** 操作を始められなかったときの文。別の操作が進行中（aborted）なら、そのことを伝える。 */
export function describeFailure(name: string, err: unknown): string {
  return failureMessage(`${name}の開始`, err, {
    [Code.Aborted]: "別の操作が進行中です。終わってからもう一度試してください",
  });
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
    <Paper component="section" aria-label="クラスタの操作" withBorder p="sm" radius="sm">
      <Stack gap="xs">
        <Title order={2} size="h3">
          クラスタの操作
        </Title>
        <Group gap="xs">
          {operations.map((op) => (
            <Button key={op.label} {...op.look} disabled={pending} onClick={() => run(op)}>
              {op.label}
            </Button>
          ))}
        </Group>
        {failure ? <Alert color="danger">{failure}</Alert> : null}
        {progress ? <Progress progress={progress} /> : null}
      </Stack>
    </Paper>
  );
}

/** 届いた最新の手順。実行中は読み込み中の表示を添え、失敗したらその理由を出す。 */
function Progress({ progress }: { progress: ClusterProgress }) {
  return (
    <>
      <Group gap="xs">
        {progress.status === "started" ? <Loader size="xs" /> : null}
        <Text size="sm" aria-label="手順">
          {describeProgress(progress)}
        </Text>
      </Group>
      {progress.status === "failed" ? (
        <Alert color="danger" aria-label="手順の失敗">
          {progress.step} に失敗しました: {progress.error}
        </Alert>
      ) : null}
    </>
  );
}
