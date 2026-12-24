import { Code } from "@connectrpc/connect";
import {
  Alert,
  Anchor,
  Button,
  Checkbox,
  Group,
  Loader,
  Paper,
  Stack,
  Text,
  Title,
  type ButtonProps,
} from "@mantine/core";
import { failureMessage } from "../../api/failure";
import { useState } from "react";
import { Link } from "react-router";
import { useApi, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import { UnrecordedAlert } from "../../cluster/UnrecordedAlert";
import { isUnrecorded, useUnrecorded } from "../../cluster/useUnrecorded";
import { LaunchMode, type ClusterProgress } from "../../gen/ui/v1/ui_pb";
import { startedPins, type ComponentPins } from "./componentPins";
import { ComponentVersionInputs } from "./ComponentVersionInputs";
import {
  describePlannedVersion,
  kubernetesSource,
  lastStartedVersion,
  startRequest,
  type StartInput,
} from "./kubernetesVersion";
import { startedLaunchChoice, type LaunchChoice } from "./launchMode";
import { PlannedVersionSkew } from "./PlannedVersionSkew";
import { ReleaseNotice } from "./ReleaseNotice";
import { releasesOf } from "./releases";
import { StartConfirmModal } from "./StartConfirmModal";
import type { ClusterSources } from "./useClusterSources";
import type { ComponentList } from "./useComponentList";
import { useReleases } from "./useReleases";
import { VersionInput } from "./VersionInput";

/**
 * クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC（input は起動だけが使う）、
 * look はボタンの見た目。confirm は、ボタンを押したら、呼ぶ前に確認のモーダル（StartConfirmModal）を出すこと。
 * データを消す初期化は、取り消せない操作なので赤くする。
 */
type Operation = {
  label: string;
  name: string;
  call: (cluster: ClusterClient, input: StartInput) => Promise<unknown>;
  look: Pick<ButtonProps, "color" | "variant">;
  confirm?: boolean;
};

const operations: readonly Operation[] = [
  {
    label: "クラスタを起動",
    name: "クラスタの起動",
    call: (c, input) => c.startCluster(startRequest(input)),
    look: {},
    confirm: true,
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

/** 手順の進み具合を1行で表す（例: build（etcd）: 実行中）。 */
export function describeProgress(p: ClusterProgress): string {
  const target = p.target ? `（${p.target}）` : "";
  return `${p.step}${target}: ${progressLabels[p.status] ?? p.status}`;
}

/**
 * クラスタの起動、停止、データの初期化のボタンと、起動のし方（全体とコンポーネントごとのバージョン、最初から記録するか）の
 * 入力と、起動の前の確認、手順の進み具合。list はバージョンを選べるコンポーネントの一覧、clusterSources は最後の起動の
 * 参照先と渡し方と、デフォルトのバージョン。
 * 操作はすぐに返り、進み具合は cluster-progress のイベントで届くので、届いた最新の手順を出す。
 * バージョンの入力は、書き換えるまでは最後に起動したバージョンを出す。それを読めるまでは、入力も起動もできないようにする（空の入力を
 * 見てデフォルトで起動するつもりでも、読めたときに最後のバージョンに変わるため）。
 */
export function ClusterControls({ list, clusterSources }: { list: ComponentList; clusterSources: ClusterSources }) {
  const { cluster } = useApi();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [progress, setProgress] = useState<ClusterProgress>();
  const releases = useReleases();
  const { unrecorded, clear: clearUnrecorded } = useUnrecorded();
  const [typed, setTyped] = useState<string>();
  const [typedPins, setTypedPins] = useState<ComponentPins>();
  const [chosenLaunch, setChosenLaunch] = useState<LaunchChoice>();
  const [record, setRecord] = useState(false);
  const [confirming, setConfirming] = useState<Operation>();
  useEvents("cluster-progress", (p) => {
    if (!isUnrecorded(p)) {
      setProgress(p);
    }
  });
  const components = list.state === "loaded" ? list.components : [];
  const loading = clusterSources.state === "loading";
  const { lastStarted, lastLaunchMode, defaultVersion } =
    clusterSources.state === "loaded"
      ? clusterSources
      : { lastStarted: [], lastLaunchMode: LaunchMode.UNSPECIFIED, defaultVersion: "" };
  const started = lastStartedVersion(lastStarted);
  const version = typed ?? started;
  const lastPins = startedPins(lastStarted, components);
  const pins = typedPins ?? lastPins;
  const launch = chosenLaunch ?? startedLaunchChoice(lastLaunchMode, lastPins);

  const releaseSources = releases.value.state === "loaded" ? releases.value.list.sources : [];

  const input: StartInput = { version, pins, launch, record };
  const run = (op: Operation, resetData = false) => {
    setConfirming(undefined);
    setPending(true);
    setFailure(undefined);
    clearUnrecorded();
    op.call(cluster, { ...input, resetData }).then(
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
        <VersionInput
          label="Kubernetes のバージョン"
          description="正式リリースの一覧から選ぶか、起動するソースのタグ、ブランチ、コミットのどれかを書きます（例: v1.37.0）。空なら、最後に起動したバージョンではなく、デフォルトのバージョンで起動します。etcd は、このバージョンの build/dependencies.yaml に書かれたバージョンになります。"
          placeholder={
            loading
              ? "最後に起動したバージョンを読み込み中"
              : `空ならデフォルトのバージョン${defaultVersion ? `（${defaultVersion}）` : ""}`
          }
          value={version}
          releases={releasesOf(releaseSources, kubernetesSource)?.releases ?? []}
          disabled={pending || loading}
          onChange={setTyped}
          maw={480}
        />
        <ReleaseNotice releases={releases} version={version} disabled={pending || loading} onChoose={setTyped} />
        <Text size="sm" aria-label="起動するバージョン">
          {loading
            ? "最後に起動したバージョンを読み込んでいます。読み込みが終わるまで、クラスタを起動できません。"
            : describePlannedVersion({ version, pins }, { defaultVersion, started })}
        </Text>
        {clusterSources.state === "failed" ? (
          <Alert color="neutral" aria-label="最後に起動したバージョン">
            最後に起動したバージョンを読めませんでした: {clusterSources.message}
          </Alert>
        ) : null}
        <Text size="sm" c="dimmed">
          観測できる処理は、バージョンによって違います。起動したあと、
          <Anchor component={Link} to="/features" viewTransition inherit>
            使える機能
          </Anchor>
          のページで、観測できない箇所とその理由を確かめられます。
        </Text>
        <ComponentVersionInputs
          components={components}
          sources={lastStarted}
          pins={pins}
          releases={releaseSources}
          unchecked={list.state === "failed"}
          disabled={pending || loading}
          onChange={setTypedPins}
        />
        <PlannedVersionSkew version={version} pins={pins} />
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
            <Button
              key={op.label}
              {...op.look}
              disabled={pending || (loading && op.confirm === true)}
              onClick={() => (op.confirm ? setConfirming(op) : run(op))}
            >
              {op.label}
            </Button>
          ))}
        </Group>
        <StartConfirmModal
          opened={confirming !== undefined}
          input={input}
          onLaunchChange={setChosenLaunch}
          onStart={(resetData) => (confirming ? run(confirming, resetData) : undefined)}
          onClose={() => setConfirming(undefined)}
        />
        {failure ? <Alert color="danger">{failure}</Alert> : null}
        {progress ? <Progress progress={progress} /> : null}
        <UnrecordedAlert unrecorded={unrecorded} />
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
