import { Code } from "@connectrpc/connect";
import { Alert, Button, Group, Loader, Paper, Stack, Text, TextInput, Title, type ButtonProps } from "@mantine/core";
import { errorText, failureMessage } from "../../api/failure";
import { useCallback, useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import { useReloadable } from "../../api/loadable";
import type { ClusterProgress } from "../../gen/ui/v1/ui_pb";
import { lastStartedVersion, lineProbeNotice, startRequest } from "./kubernetesVersion";

/**
 * クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC（version は入力した
 * Kubernetes のバージョン。起動だけが使う）、look はボタンの見た目。
 * データを消す初期化は、取り消せない操作なので赤くする。
 */
type Operation = {
  label: string;
  name: string;
  call: (cluster: ClusterClient, version: string) => Promise<unknown>;
  look: Pick<ButtonProps, "color" | "variant">;
};

const operations: readonly Operation[] = [
  {
    label: "クラスタを起動",
    name: "クラスタの起動",
    call: (c, version) => c.startCluster(startRequest(version)),
    look: {},
  },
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
 * クラスタの起動、停止、データの初期化のボタンと、起動する Kubernetes のバージョンの入力と、手順の進み具合。
 * 操作はすぐに返り、進み具合は cluster-progress のイベントで届くので、届いた最新の手順を出す。
 * バージョンの入力は、書き換えるまでは最後に起動したバージョンを出す（起動の手順が終わるたびに読み直す）。
 */
export function ClusterControls() {
  const { cluster } = useApi();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [progress, setProgress] = useState<ClusterProgress>();
  const [typed, setTyped] = useState<string>();
  const fetchSources = useCallback(
    (signal: AbortSignal) =>
      cluster.listSources({}, { signal }).then((res) => ({ version: lastStartedVersion(res.sources) })),
    [cluster],
  );
  const { value: started, reload } = useReloadable(fetchSources, errorText);
  useEvents("cluster-progress", (p) => {
    setProgress(p);
    if (p.status === "succeeded" || p.status === "failed") {
      reload();
    }
  });
  const version = typed ?? (started.state === "loaded" ? started.version : "");
  const notice = lineProbeNotice(version);

  const run = (op: Operation) => {
    setPending(true);
    setFailure(undefined);
    op.call(cluster, version).then(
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
        <TextInput
          label="Kubernetes のバージョン"
          description="起動するソースのタグ、ブランチ、コミットのどれかを書きます（例: v1.37.0）。空ならデフォルトのバージョンで起動します。etcd は、このバージョンの build/dependencies.yaml に書かれたバージョンになります。"
          placeholder="空ならデフォルトのバージョン"
          value={version}
          disabled={pending}
          onChange={(e) => setTyped(e.currentTarget.value)}
          maw={480}
        />
        {notice ? (
          <Alert color="warning" aria-label="行の観測についての案内">
            {notice}
          </Alert>
        ) : null}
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
