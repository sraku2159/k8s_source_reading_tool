import { Alert, Button, Group, List, Progress, ScrollArea, Stack, Text } from "@mantine/core";
import { useCallback, useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import { useFetched } from "../../api/loadable";
import { formatDateTime } from "../../api/timestamp";
import type { PreviewTraceDeletionResponse, TraceSummary } from "../../gen/ui/v1/ui_pb";
import { AppModal } from "../../ui/AppModal";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { FailureAlert, FailureText } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { UnreadableNotice } from "../../ui/UnreadableNotice";
import {
  deleteTraces,
  describeCaptures,
  describeDone,
  describeRemoveButton,
  describeSooner,
  groupKept,
  startOf,
  triedCount,
  type DeletionFailure,
  type DeletionProgress,
} from "./traceDeletion";
import { traceLabel } from "./traceList";
import { describeTraceError } from "./traceView";

const titles: Record<Phase["state"], string> = {
  confirming: "トレースを消す前の確認",
  deleting: "トレースを消しています",
  done: "トレースを消した結果",
};

type Phase =
  | { state: "confirming" }
  | { state: "deleting"; progress: DeletionProgress; stopping: boolean }
  | { state: "done"; progress: DeletionProgress; unreachable: FailureNotice | undefined };

const previewFailure = (err: unknown) => describeTraceError("消すものの確認", err);

/**
 * 選んだトレース selected を消す前の確認と、消しているあいだの進み具合と、結果
 * （docs/decisions/0029-source-edit-versions.md の「トレースを手で消す」）。開いたときに、消えるものと残すものをバックエンドに
 * 問い合わせ、消すボタンを押したときだけ消す。消しているあいだは閉じず、途中でやめるボタンを表示する。ほかのページに移ると、残りを
 * 消さずにやめる。
 * onDeleted は、消し終えたかやめたときに呼ぶ（一覧の取り直し）。
 */
export function TraceDeletionModal({
  selected,
  onDeleted,
  onClose,
}: {
  selected: readonly TraceSummary[];
  onDeleted: () => void;
  onClose: () => void;
}) {
  const { traces } = useApi();
  const [phase, setPhase] = useState<Phase>({ state: "confirming" });
  // 開いているあいだに一覧が変わっても、確かめたものだけを消す。
  const [targets] = useState(selected);
  const running = useRef<AbortController>(undefined);
  useEffect(() => () => running.current?.abort(), []);

  const remove = async (ids: readonly string[]) => {
    const controller = new AbortController();
    running.current = controller;
    const show = (progress: DeletionProgress) =>
      setPhase({ state: "deleting", progress, stopping: controller.signal.aborted });
    show(startOf(ids));
    const { progress, unreachable } = await deleteTraces(
      ids,
      (id) => traces.deleteTrace({ id }),
      show,
      controller.signal,
    );
    setPhase({ state: "done", progress, unreachable });
    onDeleted();
  };
  const stop = () => {
    running.current?.abort();
    setPhase((p) => (p.state === "deleting" ? { ...p, stopping: true } : p));
  };

  return (
    <AppModal opened title={titles[phase.state]} onClose={onClose} busy={phase.state === "deleting"}>
      {phase.state === "confirming" ? (
        <Confirm targets={targets} onRemove={(ids) => void remove(ids)} onClose={onClose} />
      ) : phase.state === "deleting" ? (
        <Deleting progress={phase.progress} stopping={phase.stopping} onStop={stop} />
      ) : (
        <Done targets={targets} progress={phase.progress} unreachable={phase.unreachable} onClose={onClose} />
      )}
    </AppModal>
  );
}

function Confirm({
  targets,
  onRemove,
  onClose,
}: {
  targets: readonly TraceSummary[];
  onRemove: (ids: readonly string[]) => void;
  onClose: () => void;
}) {
  const { traces } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces
        .previewTraceDeletion({ ids: targets.map((t) => t.id) }, { signal })
        .then((preview) => ({ preview, at: Date.now() })),
    [traces, targets],
  );
  const loaded = useFetched("", fetch, previewFailure);
  const deletable = loaded.state === "loaded" ? loaded.preview.deletable : [];
  const removable = loaded.state === "loaded" ? deletable.length : loaded.state;
  return (
    <>
      {loaded.state === "loading" ? (
        <Loading>選んだ {targets.length} 件で、消えるものと残るものを調べています</Loading>
      ) : loaded.state === "failed" ? (
        <FailureAlert failure={loaded.failure} />
      ) : (
        <PreviewView targets={targets} preview={loaded.preview} at={loaded.at} />
      )}
      <Group gap="xs" justify="flex-end">
        {/* 元に戻せないので、開いてすぐ Enter を押しても消えないように、はじめは消さないほうを選んでおく。 */}
        <Button data-autofocus variant="default" onClick={onClose}>
          消さない
        </Button>
        <Button
          leftSection={<Glyph icon={actionIcons.remove} />}
          color="danger"
          disabled={deletable.length === 0}
          onClick={() => onRemove(deletable)}
        >
          {describeRemoveButton(removable)}
        </Button>
      </Group>
    </>
  );
}

/** 消えるもの、残すものとその理由、ほかのトレースへの影響。at は、確かめた時刻（ミリ秒）。 */
function PreviewView({
  targets,
  preview,
  at,
}: {
  targets: readonly TraceSummary[];
  preview: PreviewTraceDeletionResponse;
  at: number;
}) {
  const missing = targets.length - preview.deletable.length - preview.kept.length;
  const sooner = describeSooner(preview.sooner, at);
  return (
    <>
      {preview.deletable.length > 0 ? (
        <Stack gap={4} component="section" aria-label="消えるもの">
          <Text size="sm" fw={600}>
            {`選んだ ${targets.length} 件のうち、${preview.deletable.length} 件を消します。元には戻せません。`}
          </Text>
          <Text size="sm">記録したステップと、引数やローカル変数の値が消えます。</Text>
          {preview.capturesError === "" ? (
            <Text size="sm">{describeCaptures(preview.captures, preview.captureDiskUsage)}</Text>
          ) : null}
          <Text size="sm" c="dimmed">
            ソースコード、etcd のデータ、「スナップショットを取る」で取ったスナップショットは消えません。
          </Text>
        </Stack>
      ) : null}
      {preview.capturesError ? (
        <Alert color="warning" title="スナップショットの一覧を読めませんでした">
          一緒に消えるスナップショットがあるかは分かりません。関数の入口でスナップショットを取ったトレースは、消せずに残ることがあります。コンポーネントのコンテナが動いていれば、トレースもスナップショットも消せます。
          <ErrorDetail text={preview.capturesError} />
        </Alert>
      ) : null}
      {groupKept(preview.kept).map((g) => (
        <Stack key={g.reason} gap={4} component="section" aria-label="残すもの">
          <Text size="sm" fw={600}>{`${g.ids.length} 件は消しません。`}</Text>
          <Text size="sm">{g.text}</Text>
          <TraceNames ids={g.ids} targets={targets} />
        </Stack>
      ))}
      {missing > 0 ? <Text size="sm">{`選んだトレースのうち ${missing} 件は、すでに消えています。`}</Text> : null}
      {sooner ? (
        <Alert color="warning" title="残るトレースの一部は、自動で消える時期が早まります">
          {sooner}
        </Alert>
      ) : null}
      <UnreadableNotice items={preview.unreadable} />
    </>
  );
}

function Deleting({
  progress,
  stopping,
  onStop,
}: {
  progress: DeletionProgress;
  stopping: boolean;
  onStop: () => void;
}) {
  const tried = triedCount(progress);
  const total = tried + progress.rest.length;
  return (
    <>
      <Text size="sm" role="status">
        {`${total} 件のうち ${tried} 件の処理が終わりました。`}
      </Text>
      <Progress value={total === 0 ? 100 : (tried / total) * 100} aria-label="処理が終わった割合" />
      {progress.failed.length > 0 ? (
        <Text size="sm">{`${progress.failed.length} 件は消せませんでした。理由は、すべての処理が終わってから表示します。`}</Text>
      ) : null}
      <Text size="sm" c="dimmed">
        ほかのページに移るか、このページを閉じると、残りのトレースを消さずに終わります。
      </Text>
      <Group justify="flex-end">
        <Button variant="default" disabled={stopping} onClick={onStop}>
          {stopping ? "止めています" : "残りを消さずに止める"}
        </Button>
      </Group>
    </>
  );
}

function Done({
  targets,
  progress,
  unreachable,
  onClose,
}: {
  targets: readonly TraceSummary[];
  progress: DeletionProgress;
  unreachable: FailureNotice | undefined;
  onClose: () => void;
}) {
  return (
    <>
      <Alert color={progress.deleted > 0 ? "success" : "neutral"} role="status">
        {describeDone(progress, unreachable !== undefined)}
      </Alert>
      <FailureAlert failure={unreachable} />
      {progress.failed.length > 0 ? <Failures targets={targets} failed={progress.failed} /> : null}
      <Group justify="flex-end">
        <Button data-autofocus variant="default" onClick={onClose}>
          閉じる
        </Button>
      </Group>
    </>
  );
}

/** 消せなかったトレースと、それぞれの理由。 */
function Failures({ targets, failed }: { targets: readonly TraceSummary[]; failed: readonly DeletionFailure[] }) {
  return (
    <Alert color="danger" title={`${failed.length} 件は消せませんでした`}>
      <ScrollArea.Autosize mah={240}>
        <List size="sm" aria-label="消せなかったトレース">
          {failed.map((f) => (
            <List.Item key={f.id}>
              {traceName(f.id, targets)}: <FailureText failure={f.failure} />
            </List.Item>
          ))}
        </List>
      </ScrollArea.Autosize>
    </Alert>
  );
}

function TraceNames({ ids, targets }: { ids: readonly string[]; targets: readonly TraceSummary[] }) {
  return (
    <ScrollArea.Autosize mah={160}>
      <List size="sm" aria-label="残すトレース">
        {ids.map((id) => (
          <List.Item key={id}>{traceName(id, targets)}</List.Item>
        ))}
      </List>
    </ScrollArea.Autosize>
  );
}

/** トレースの題名と送信した時刻。一覧と同じ書き方にする。 */
function traceName(id: string, targets: readonly TraceSummary[]): string {
  const trace = targets.find((t) => t.id === id);
  return trace ? `${traceLabel(trace)}（${formatDateTime(trace.startedAt)}）` : id;
}
