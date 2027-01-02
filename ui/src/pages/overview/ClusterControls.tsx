import { Code } from "@connectrpc/connect";
import { Alert, Anchor, Button, Checkbox, Group, Paper, Stack, Text, Title, type ButtonProps } from "@mantine/core";
import { failureNotice, type FailureNotice } from "../../api/failure";
import { useState } from "react";
import { Link } from "react-router";
import { useApi, useDropped, useEvents } from "../../api/ApiProvider";
import type { ClusterClient } from "../../api/client";
import { ActionError } from "../../ui/ActionError";
import { UnrecordedAlert } from "../../cluster/UnrecordedAlert";
import { isUnrecorded, useUnrecorded } from "../../cluster/useUnrecorded";
import { RunningOperationNote } from "../../cluster/RunningOperationNote";
import { useOperationLog } from "../../cluster/useOperationLog";
import { useRunningOperation } from "../../cluster/useRunningOperation";
import { LaunchMode, type ClusterProgress, type ComponentState } from "../../gen/ui/v1/ui_pb";
import { startedPins, type ComponentPins } from "./componentPins";
import { ComponentVersionInputs } from "./ComponentVersionInputs";
import {
  describeEmptyVersion,
  describePlannedVersion,
  kubernetesSource,
  lastStartedVersion,
  startRequest,
  versionChange,
  type StartInput,
} from "./kubernetesVersion";
import { startedLaunchChoice, type LaunchChoice } from "./launchMode";
import { OperationActivity } from "./OperationActivity";
import { ProgressStatus } from "./ProgressStatus";
import { PlannedVersionSkew } from "./PlannedVersionSkew";
import { ReleaseNotice } from "./ReleaseNotice";
import { releasesOf } from "./releases";
import { ResetDataConfirmModal } from "./ResetDataConfirmModal";
import { StartConfirmModal } from "./StartConfirmModal";
import { runningComponents, unfinishedStops } from "./unfinishedStops";
import { forgotLastStart, type ClusterSources, type LoadedClusterSources } from "./useClusterSources";
import type { ComponentList } from "./useComponentList";
import { UncheckedVersionNotice } from "./UncheckedVersionNotice";
import { useReleases } from "./useReleases";
import { VersionInput } from "./VersionInput";
import { ErrorDetail } from "../../ui/ErrorDetail";

/**
 * クラスタの操作。label はボタンの文字、name は失敗の文に入れる操作の名前、call は呼ぶ RPC（input は起動だけが使う）、
 * look はボタンの見た目。confirm は、ボタンを押したら、呼ぶ前に出す確認のモーダル（start は StartConfirmModal、reset-data は
 * ResetDataConfirmModal）。
 * データを消す初期化は、取り消せない操作なので赤くする。
 */
type Operation = {
  label: string;
  name: string;
  call: (cluster: ClusterClient, input: StartInput) => Promise<unknown>;
  look: Pick<ButtonProps, "color" | "variant">;
  confirm?: "start" | "reset-data";
};

/**
 * 確認を開いたときの操作と入力。開いているあいだに、新しいリリースが見つかるか、最後の起動を読み直しても、確認に出した内容で
 * 起動するように、開いたときのものを残す。
 */
interface Confirming {
  op: Operation;
  input: StartInput;
}

const operations: readonly Operation[] = [
  {
    label: "クラスタを起動",
    name: "クラスタの起動",
    call: (c, input) => c.startCluster(startRequest(input)),
    look: {},
    confirm: "start",
  },
  { label: "クラスタを停止", name: "クラスタの停止", call: (c) => c.stopCluster({}), look: { variant: "default" } },
  {
    label: "データを初期化",
    name: "データの初期化",
    call: (c) => c.resetData({}),
    look: { color: "danger", variant: "light" },
    confirm: "reset-data",
  },
];

/** 別の操作が進行中で断られた理由。その操作が終わったあとも残る文なので、断られたときのこととして書く。 */
const busyReason = "別の操作が進行中だったので、始めていません。その操作が終わってから、もう一度試してください";

/** 操作を始められなかったときの文。別の操作が進行中（aborted）なら、そのことを伝える。 */
export function describeFailure(name: string, err: unknown): FailureNotice {
  return failureNotice(`${name}の開始`, err, {
    [Code.Aborted]: busyReason,
    [Code.AlreadyExists]: "別のトレースを記録しています。その記録を終えてからもう一度試してください",
  });
}

/**
 * クラスタの起動、停止、データの初期化のボタンと、起動のし方（全体とコンポーネントごとのバージョン、最初から記録するか）の
 * 入力と、起動とデータの初期化の前の確認、手順の進み具合と操作のログ。list はバージョンを選べるコンポーネントの一覧、clusterSources は最後の起動の
 * 参照先と渡し方と、デフォルトのバージョン、states はコンポーネントの今の状態。
 * 操作はすぐに返り、進み具合は cluster-progress のイベントで届くので、届いた最新の手順を出す。ページを開いてからまだ届いて
 * いないか、イベントが欠けたら、操作のログ（useOperationLog）のいまの手順を出す。
 * バージョンの入力は、書き換えるまでは最後に起動したバージョンを出す。それを読めるまでは、入力も起動もできないようにする（空の入力を
 * 見てデフォルトで起動するつもりでも、読めたときに最後のバージョンに変わるため）。前に起動したバージョンが分からないとき
 * （forgotLastStart）は、入力が空のままでは起動できないようにする。
 */
export function ClusterControls({
  list,
  clusterSources,
  states,
}: {
  list: ComponentList;
  clusterSources: ClusterSources;
  states: readonly ComponentState[];
}) {
  const { cluster } = useApi();
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<FailureNotice>();
  const [progress, setProgress] = useState<ClusterProgress>();
  const [missed, setMissed] = useState(false);
  const { operation, reload: reloadOperation } = useRunningOperation();
  const operationLog = useOperationLog(operation);
  const releases = useReleases();
  const { unrecorded, clear: clearUnrecorded } = useUnrecorded();
  const [typed, setTyped] = useState<string>();
  const [typedPins, setTypedPins] = useState<ComponentPins>();
  const [chosenLaunch, setChosenLaunch] = useState<LaunchChoice>();
  const [record, setRecord] = useState(false);
  const [confirming, setConfirming] = useState<Confirming>();
  const [lastRead, setLastRead] = useState<LoadedClusterSources>();
  if (clusterSources.state === "loaded" && clusterSources !== lastRead) {
    setLastRead(clusterSources);
  }
  useEvents("cluster-progress", (p) => {
    if (!isUnrecorded(p)) {
      setProgress(p);
      setMissed(false);
    }
  });
  // 欠けたイベントに、この手順の終わりか次の手順の始まりが入っていた可能性がある。次のイベントが届くまでは、操作のログから読んだ
  // いまの手順を出す。失敗の表示は、ほかの手順が動いていなければ、直し方を読めるように残す。
  useDropped(() => {
    setMissed(true);
    setProgress((p) => (p?.status === "failed" ? p : undefined));
  });
  const components = list.state === "loaded" ? list.components : [];
  const loading = clusterSources.state === "loading";
  const releaseSources = releases.list?.sources ?? [];
  const kubernetesReleases = releasesOf(releaseSources, kubernetesSource);
  // 読み直せなかったときは、前に読んだものを使う。最後に起動したバージョンの入力が空になって、デフォルトで起動することがないように。
  const { lastStarted, lastLaunchMode, ...sourceDefaults } = lastRead ?? {
    lastStarted: [],
    lastLaunchMode: LaunchMode.UNSPECIFIED,
    defaultVersion: "",
  };
  // 一覧を確かめると、デフォルト（最新の正式リリース）が変わることがあるので、一覧の答えにあるほうを使う。
  const defaultVersion = kubernetesReleases?.defaultRef || sourceDefaults.defaultVersion;
  const started = lastStartedVersion(lastStarted);
  const version = typed ?? started;
  const lastPins = startedPins(lastStarted, components);
  // 最後に起動したバージョンが分からないまま、空の入力をデフォルト（最新の正式リリース）と読むと、前のバージョンに戻せなくなることが
  // あるので、起動するバージョンを書くまで待つ。
  const needsVersion = !loading && version.trim() === "" && forgotLastStart(lastRead);
  const pins = typedPins ?? lastPins;
  const launch = chosenLaunch ?? startedLaunchChoice(lastLaunchMode, lastPins);

  // 入力が空でも、画面に出したデフォルトを指定して起動する。
  const input: StartInput = { version: version.trim() || defaultVersion, pins, launch, record };
  // 読み直せなかったあとは、別の画面などから違うバージョンで起動しているかもしれない。前の起動の記録を読み戻せないときは、lastStarted が
  // 空でも、起動したことがないのではない。
  const lastKnown =
    clusterSources.state === "loaded" && (lastStarted.length > 0 || clusterSources.notRestored.length === 0);
  // 確認を開いているあいだに別の操作で起動し直していたら、そのあとのバージョンと比べる。
  const change = versionChange(
    confirming?.input ?? input,
    lastKnown ? { sources: lastStarted, version: started, pins: lastPins } : undefined,
  );
  // 確認のある操作は、始められるまで確認を閉じない。断られたときに、選んだ内容を残したまま、理由をその場に出すため。
  const run = (op: Operation, input: StartInput) => {
    setPending(true);
    setFailure(undefined);
    clearUnrecorded();
    op.call(cluster, input).then(
      () => {
        setPending(false);
        setConfirming(undefined);
      },
      (err: unknown) => {
        setPending(false);
        reloadOperation();
        setFailure(describeFailure(op.name, err));
      },
    );
  };

  const confirm = (op: Operation) => {
    setFailure(undefined);
    setConfirming({ op, input });
  };

  const logged = operationLog.log?.step?.progress;
  const shownProgress = missed ? (logged ?? progress) : (progress ?? logged);

  return (
    <Paper component="section" aria-label="クラスタの操作" withBorder p="sm" radius="sm">
      <Stack gap="xs">
        <Title order={2} size="h3">
          クラスタの操作
        </Title>
        <VersionInput
          label="Kubernetes のバージョン"
          description={`正式リリースの一覧から選ぶか、起動するソースのタグ、ブランチ、コミットのどれかを書きます（例: v1.37.0）。${describeEmptyVersion({ needsVersion, started })}etcd は、このバージョンの build/dependencies.yaml に書かれたバージョンになります。`}
          placeholder={
            loading
              ? "最後に起動したバージョンを読み込み中"
              : needsVersion
                ? "起動するバージョンを入れてください"
                : `空ならデフォルトのバージョン${defaultVersion ? `（${defaultVersion}）` : ""}`
          }
          value={version}
          releases={kubernetesReleases?.releases ?? []}
          disabled={pending || loading}
          onChange={setTyped}
          maw={480}
        />
        <ReleaseNotice releases={releases} version={version} disabled={pending || loading} onChoose={setTyped} />
        <Text size="sm" aria-label="起動するバージョン">
          {loading
            ? "最後に起動したバージョンを読み込んでいます。読み込みが終わるまで、クラスタを起動できません。"
            : needsVersion
              ? "最後に起動したバージョンが分かりません。新しいバージョンで起動すると、前のバージョンに戻せなくなることがあるので、起動するバージョンを入れるまで、クラスタを起動できません。最新の正式リリースで起動するときも、一覧から選んでください。"
              : describePlannedVersion(
                  { version, pins },
                  { defaultVersion, latest: kubernetesReleases?.releases[0]?.tag, started: lastKnown ? started : "" },
                )}
        </Text>
        {clusterSources.state === "failed" ? (
          <Alert color="neutral" aria-label="最後に起動したバージョン">
            {lastRead
              ? "最後に起動したバージョンを読み直せませんでした。前に読んだものを出しています。"
              : "最後に起動したバージョンを読めませんでした。"}
            <ErrorDetail text={clusterSources.failure.detail} />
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
        <UncheckedVersionNotice sources={releaseSources} version={input.version} pins={pins} />
        <PlannedVersionSkew version={input.version} pins={pins} />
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
              disabled={pending || operation !== "" || ((loading || needsVersion) && op.confirm === "start")}
              onClick={() => (op.confirm ? confirm(op) : run(op, input))}
            >
              {op.label}
            </Button>
          ))}
        </Group>
        <StartConfirmModal
          opened={confirming?.op.confirm === "start"}
          input={{ ...(confirming?.input ?? input), launch }}
          releases={releaseSources}
          // 頼んでいる途中に見える操作は、いま始まった起動のことがある。
          operation={pending ? "" : operation}
          states={states}
          notRestored={clusterSources.state === "loaded" ? clusterSources.notRestored : []}
          starting={pending}
          failure={failure}
          change={change}
          onLaunchChange={setChosenLaunch}
          onStart={(resets) =>
            confirming ? run(confirming.op, { ...confirming.input, launch, ...resets }) : undefined
          }
          onClose={() => setConfirming(undefined)}
        />
        <ResetDataConfirmModal
          opened={confirming?.op.confirm === "reset-data"}
          running={runningComponents(states)}
          stuck={unfinishedStops(states).stuck.map(({ name }) => name)}
          unreadable={states.filter((s) => s.stateError !== "").map((s) => s.component)}
          operation={pending ? "" : operation}
          resetting={pending}
          failure={failure}
          onReset={() => (confirming ? run(confirming.op, confirming.input) : undefined)}
          onClose={() => setConfirming(undefined)}
        />
        <RunningOperationNote operation={operation} blocked="クラスタの起動、停止、データの初期化は始められません" />
        {confirming ? null : <ActionError failure={failure} />}
        {shownProgress ? <ProgressStatus progress={shownProgress} states={states} /> : null}
        <OperationActivity state={operationLog} />
        <UnrecordedAlert unrecorded={unrecorded} />
      </Stack>
    </Paper>
  );
}
