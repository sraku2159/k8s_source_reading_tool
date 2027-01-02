import { Anchor, Badge, Button, Code, Group, NativeSelect, Stack, Text, Title } from "@mantine/core";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import type { FailureNotice } from "../../api/failure";
import { useReloadable } from "../../api/loadable";
import type { TraceSummary, Unreadable } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { operationLabel, traceLabel, traceUrl } from "../trace/traceList";
import { formatDateTime } from "../../api/timestamp";
import { describeGoalError, goalTraceRows, tracesOutside } from "./goals";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

const listFailure = (err: unknown) => describeGoalError("トレースの一覧の取得", err);

/**
 * ゴールのトレースの一覧（docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。ゴールのページから記録したトレースを、
 * 足した順に出す。送ったオブジェクトと時刻は、トレースの一覧（ListTraces）から引く。開いているゴールには、記録済みのトレースを
 * 選んで入れられる。onAdd は、入れられなければその通知を返す。recording は、いま記録の途中のトレースの ID（ほかのゴールのものもある）。
 */
export function GoalTraces({
  traceIds,
  recording,
  closed,
  onAdd,
}: {
  traceIds: readonly string[];
  recording: string | undefined;
  closed: boolean;
  onAdd: (traceId: string) => Promise<FailureNotice | undefined>;
}) {
  return (
    <Stack component="section" aria-labelledby="goal-traces-heading" gap="xs">
      <Title order={2} size="h4" id="goal-traces-heading">
        このゴールのトレース
      </Title>
      {traceIds.length === 0 ? (
        <EmptyState>
          {closed
            ? "トレースを入れずに閉じたゴールです。もう一度開くと、トレースを入れられます。"
            : "まだありません。「このゴールの YAML を送る」から送ると、記録したトレースがここに入ります。"}
        </EmptyState>
      ) : null}
      <TraceRows traceIds={traceIds} recording={recording} picker={closed ? undefined : onAdd} />
    </Stack>
  );
}

function TraceRows({
  traceIds,
  recording,
  picker,
}: {
  traceIds: readonly string[];
  recording: string | undefined;
  picker: ((traceId: string) => Promise<FailureNotice | undefined>) | undefined;
}) {
  const { traces } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces.listTraces({}, { signal }).then((res) => ({ summaries: res.traces, unreadable: res.unreadable })),
    [traces],
  );
  const { value: list, reload } = useReloadable(fetch, listFailure);
  // 読んだあとでトレースがゴールに足されるか、記録が始まるか終わったら、要約を読み直す。
  const key = [recording ?? "", ...traceIds].join("\u0000");
  const shown = useRef(key);
  useEffect(() => {
    if (shown.current !== key) {
      shown.current = key;
      reload();
    }
  }, [key, reload]);
  switch (list.state) {
    case "loading":
      return <Loading>トレースの一覧を取得中</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return (
        <>
          {traceIds.length > 0 ? (
            <LoadedRows
              traceIds={traceIds}
              recording={recording}
              summaries={list.summaries}
              unreadable={list.unreadable.filter((u) => traceIds.includes(u.id))}
            />
          ) : null}
          {picker ? <TracePicker traces={tracesOutside(list.summaries, traceIds)} onAdd={picker} /> : null}
        </>
      );
  }
}

/** 記録済みのトレースを選んで、ゴールに入れるフォーム。traces は、まだ入っていないもの。 */
function TracePicker({
  traces,
  onAdd,
}: {
  traces: readonly TraceSummary[];
  onAdd: (traceId: string) => Promise<FailureNotice | undefined>;
}) {
  const [picked, setPicked] = useState("");
  const [adding, setAdding] = useState(false);
  const [failure, setFailure] = useState<FailureNotice>();
  if (traces.length === 0) {
    return (
      <Text size="sm" c="dimmed">
        入れられる記録済みのトレースは、ほかにありません。
      </Text>
    );
  }
  const trace = traces.find((t) => t.id === picked) ?? traces[0];
  const add = () => {
    setAdding(true);
    void onAdd(trace.id).then((f) => {
      setAdding(false);
      setFailure(f);
    });
  };
  return (
    <>
      <Group gap="sm" align="flex-end">
        <NativeSelect
          label="記録済みのトレース"
          data={traces.map((t) => ({ value: t.id, label: pickerLabel(t) }))}
          value={trace.id}
          onChange={(e) => setPicked(e.currentTarget.value)}
          style={{ minWidth: 0, maxWidth: "100%" }}
        />
        <Button variant="default" leftSection={<Glyph icon={actionIcons.add} />} onClick={add} loading={adding}>
          ゴールに入れる
        </Button>
      </Group>
      <FailureAlert failure={failure} />
    </>
  );
}

/** トレースを選ぶ行（例: apps/v1 Deployment default/web（作成、2027-01-02 15:07:45））。 */
function pickerLabel(t: TraceSummary): string {
  const at = [operationLabel(t.object?.operation), formatDateTime(t.startedAt)].filter(Boolean).join("、");
  return `${traceLabel(t)}（${at}）`;
}

/** 結んだトレースの行。unreadable は、結んだトレースのうち読めないもの。 */
function LoadedRows({
  traceIds,
  recording,
  summaries,
  unreadable,
}: {
  traceIds: readonly string[];
  recording: string | undefined;
  summaries: readonly TraceSummary[];
  unreadable: readonly Unreadable[];
}) {
  return (
    <>
      <UnreadableNotice items={unreadable} />
      <Stack component="ol" aria-label="このゴールのトレース" gap={4} m={0} p={0} style={{ listStyle: "none" }}>
        {goalTraceRows(traceIds, summaries).map((row) => (
          <TraceRow
            key={row.id}
            id={row.id}
            summary={row.summary}
            missing={missingReason(row.id, recording, unreadable)}
          />
        ))}
      </Stack>
    </>
  );
}

/** 一覧に要約がない理由。記録を始めてすぐのトレースは、一覧にまだ出ない。 */
function missingReason(id: string, recording: string | undefined, unreadable: readonly Unreadable[]): string {
  if (id === recording) {
    return "記録を始めました";
  }
  return unreadable.some((u) => u.id === id) ? "トレースを読めません" : "トレースが見つかりません";
}

/** 1つのトレースの行。missing は、summary がない理由。 */
function TraceRow({ id, summary, missing }: { id: string; summary: TraceSummary | undefined; missing: string }) {
  if (!summary) {
    return (
      <Group component="li" gap="sm">
        <Code>{id}</Code>
        <Text size="sm" c="dimmed">
          {missing}
        </Text>
      </Group>
    );
  }
  const op = operationLabel(summary.object?.operation);
  return (
    <Group component="li" gap="sm" wrap="wrap">
      <Anchor component={Link} to={traceUrl(id)} size="sm" style={{ overflowWrap: "anywhere" }}>
        {traceLabel(summary)}
      </Anchor>
      {op ? <Text size="sm">{op}</Text> : null}
      <Text size="sm" c="dimmed">
        <time>{formatDateTime(summary.startedAt)}</time>
      </Text>
      {summary.finished ? null : (
        <Badge variant="light" size="sm">
          記録の途中
        </Badge>
      )}
      {summary.interrupted ? (
        <Badge variant="light" size="sm" color="warning">
          途中で終了
        </Badge>
      ) : null}
      {summary.submitFailed ? (
        <Badge variant="light" size="sm" color="danger">
          送信に失敗
        </Badge>
      ) : null}
    </Group>
  );
}
