import { Alert, Anchor, Button, Checkbox, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { TraceSummary } from "../gen/ui/v1/ui_pb";
import { Loading } from "./component/Loading";
import { compareCount, comparePair, toggleSelection, traceCompareUrl } from "./trace/compareSelection";
import { RecordingBadge } from "./trace/RecordingBadge";
import { RecordingControl } from "./trace/RecordingControl";
import { kindParam, objectLabel, operationLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "./trace/traceView";
import { useTraceList } from "./trace/useTraceList";

/**
 * 保存したトレースの一覧。送信した時刻の新しいものから順に並べ、押すとそのトレースを開く。URL の kind
 * （例: ?kind=Deployment）で、送信したオブジェクトの種類を絞る。2つ選ぶと、並べて比べるページを開ける。
 * 上には、kubectl など画面の外から送るときに記録を始めるボタンを置く（RecordingControl）。
 */
export function TraceListPage() {
  const [params] = useSearchParams();
  const kind = params.get(kindParam) ?? "";
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        トレースの一覧
      </Title>
      <RecordingControl />
      {kind ? (
        <Text size="sm" aria-label="絞り込み">
          種類が {kind} のトレースだけを出しています。
          <Anchor component={Link} to={traceListUrl()} viewTransition inherit>
            すべて出す
          </Anchor>
        </Text>
      ) : null}
      {/* 絞る種類を変えたら、一覧を取り直すあいだ前の一覧を出さない。 */}
      <TraceListView key={kind} kind={kind} />
    </Stack>
  );
}

function TraceListView({ kind }: { kind: string }) {
  const list = useTraceList(kind);
  const [selected, setSelected] = useState<string[]>([]);
  switch (list.state) {
    case "loading":
      return <Loading>トレースを取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.traces.length === 0) {
        return (
          <Text size="sm">
            保存したトレースはまだありません。データを送信すると、その処理のトレースが記録されます。
          </Text>
        );
      }
      return (
        <Stack gap="xs">
          <CompareLink pair={comparePair(selected, list.traces)} count={selected.length} />
          <Paper withBorder radius="sm">
            <ol aria-label="トレース" style={{ listStyle: "none", margin: 0, padding: 0 }}>
              {list.traces.map((t, i) => (
                <TraceItem
                  key={t.id}
                  trace={t}
                  first={i === 0}
                  selected={selected.includes(t.id)}
                  selectable={selected.includes(t.id) || selected.length < compareCount}
                  onToggle={() => setSelected((s) => toggleSelection(s, t.id))}
                />
              ))}
            </ol>
          </Paper>
        </Stack>
      );
  }
}

/** 選んだ2つを比べるページへのリンク。2つ選ぶまでは、選び方と、いくつ選んだかを出す。 */
function CompareLink({ pair, count }: { pair: { a: string; b: string } | undefined; count: number }) {
  if (!pair) {
    return (
      <Text
        size="sm"
        c="dimmed"
      >{`比べるトレースを${compareCount}つ選ぶと、並べて比べられます（選択中: ${count}）。`}</Text>
    );
  }
  return (
    <Group>
      <Button component={Link} to={traceCompareUrl(pair.a, pair.b)} viewTransition>
        選んだ2つを比較する
      </Button>
    </Group>
  );
}

interface TraceItemProps {
  trace: TraceSummary;
  /** 一覧の最初の行か（最初の行には、上の区切り線を引かない）。 */
  first: boolean;
  selected: boolean;
  /** まだ選べるか（選んだものか、選んだ数が比べる数に満たないとき）。 */
  selectable: boolean;
  onToggle: () => void;
}

function TraceItem({ trace, first, selected, selectable, onToggle }: TraceItemProps) {
  const op = operationLabel(trace.object?.operation);
  const label = objectLabel(trace.object);
  return (
    <Group
      component="li"
      wrap="nowrap"
      gap="sm"
      px="sm"
      py={6}
      style={first ? undefined : { borderTop: "1px solid var(--mantine-color-default-border)" }}
    >
      <Checkbox
        size="xs"
        aria-label={`比べる: ${label} ${formatDateTime(trace.startedAt)}`}
        checked={selected}
        disabled={!selectable}
        onChange={onToggle}
      />
      <Stack gap={0} style={{ flex: 1, minWidth: 0 }}>
        <Text size="sm" style={{ overflowWrap: "anywhere" }}>
          <Anchor component={Link} to={encodeURIComponent(trace.id)} viewTransition inherit fw={500}>
            {label}
          </Anchor>
          {op ? ` の${op}` : null}
        </Text>
        <Text size="xs" c="dimmed">
          <time>{formatDateTime(trace.startedAt)}</time>
          {" ・ "}
          {trace.stepCount} ステップ
        </Text>
      </Stack>
      <RecordingBadge finished={trace.finished} />
    </Group>
  );
}
