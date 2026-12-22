import { Code } from "@connectrpc/connect";
import {
  Alert,
  Button,
  Checkbox,
  Group,
  Loader,
  Paper,
  Stack,
  Text,
  TextInput,
  Title,
  type ButtonProps,
} from "@mantine/core";
import { failureMessage } from "../../api/failure";
import { useState } from "react";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import type { ClusterProgress, Component, ComponentSource } from "../../gen/ui/v1/ui_pb";
import { startedPins, type ComponentPins } from "./componentPins";
import { ComponentVersionInputs } from "./ComponentVersionInputs";
import { lastStartedVersion, lineProbeNotice, startRequest } from "./kubernetesVersion";

/** 起動のし方の入力。version は全体の Kubernetes のバージョン、pins はコンポーネントごとのバージョン、record は最初から記録するか。 */
type StartInput = { version: string; pins: ComponentPins; record: boolean };

/**
 * クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC（input は起動だけが使う）、
 * look はボタンの見た目。
 * データを消す初期化は、取り消せない操作なので赤くする。
 */
type Operation = {
  label: string;
  name: string;
  call: (cluster: ClusterClient, input: StartInput) => Promise<unknown>;
  look: Pick<ButtonProps, "color" | "variant">;
};

const operations: readonly Operation[] = [
  {
    label: "クラスタを起動",
    name: "クラスタの起動",
    call: (c, { version, record, pins }) => c.startCluster(startRequest(version, record, pins)),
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
    [Code.AlreadyExists]: "別のトレースを記録しています。その記録を終えてからもう一度試してください",
  });
}

/** 起動の記録の失敗を知らせる手順の名前（usecase.StepRecord）。起動の手順の表示を上書きしないよう、別に出す。 */
const recordStep = "record";

/** 起動を記録できなかったコンポーネントと理由を1行で表す。target が空なら、どのコンポーネントも記録していない。 */
export function describeUnrecorded(p: ClusterProgress): string {
  return `${p.target || "すべてのコンポーネント"}: ${p.error}`;
}

/** 手順の進み具合を1行で表す（例: build（etcd）: 実行中）。 */
export function describeProgress(p: ClusterProgress): string {
  const target = p.target ? `（${p.target}）` : "";
  return `${p.step}${target}: ${progressLabels[p.status] ?? p.status}`;
}

/**
 * クラスタの起動、停止、データの初期化のボタンと、起動のし方（全体とコンポーネントごとのバージョン、最初から記録するか）の
 * 入力と、手順の進み具合。components はバージョンを選べるコンポーネント、sources は最後の起動の参照先。
 * 操作はすぐに返り、進み具合は cluster-progress のイベントで届くので、届いた最新の手順を出す。
 * バージョンの入力は、書き換えるまでは最後に起動したバージョンを出す。
 */
export function ClusterControls({
  components,
  sources,
}: {
  components: readonly Component[];
  sources: readonly ComponentSource[];
}) {
  const { cluster } = useApi();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [progress, setProgress] = useState<ClusterProgress>();
  const [unrecorded, setUnrecorded] = useState<ClusterProgress[]>([]);
  const [typed, setTyped] = useState<string>();
  const [typedPins, setTypedPins] = useState<ComponentPins>();
  const [record, setRecord] = useState(false);
  useEvents("cluster-progress", (p) => {
    if (p.step === recordStep) {
      setUnrecorded((before) => [...before, p]);
      return;
    }
    setProgress(p);
  });
  const version = typed ?? lastStartedVersion(sources);
  const pins = typedPins ?? startedPins(sources);
  const notice = lineProbeNotice(version);

  const run = (op: Operation) => {
    setPending(true);
    setFailure(undefined);
    setUnrecorded([]);
    op.call(cluster, { version, pins, record }).then(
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
        <ComponentVersionInputs
          components={components}
          sources={sources}
          pins={pins}
          disabled={pending}
          onChange={setTypedPins}
        />
        <Checkbox
          label="起動を最初から記録する"
          description="各コンポーネントのプロセスを最初の命令の前で待たせ、観測を付けてから動かします。起動してすぐ終わったコンポーネントも、終わるまでに呼んだ関数を読めます。起動が終わるか失敗すると記録も終わり、「トレース」の一覧に入ります。ブレークポイントは、この設定によらず、動かす前に置きます。"
          checked={record}
          disabled={pending}
          onChange={(e) => setRecord(e.currentTarget.checked)}
          maw={640}
        />
        <Group gap="xs">
          {operations.map((op) => (
            <Button key={op.label} {...op.look} disabled={pending} onClick={() => run(op)}>
              {op.label}
            </Button>
          ))}
        </Group>
        {failure ? <Alert color="danger">{failure}</Alert> : null}
        {progress ? <Progress progress={progress} /> : null}
        {unrecorded.length > 0 ? (
          <Alert color="warning" title="起動を記録できませんでした">
            {unrecorded.map((p, i) => (
              <Text key={i} size="sm">
                {describeUnrecorded(p)}
              </Text>
            ))}
            <Text size="sm">起動は、記録に関係なく続けます。</Text>
          </Alert>
        ) : null}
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
