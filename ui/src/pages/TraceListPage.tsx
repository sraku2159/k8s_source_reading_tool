import { Anchor, Button, Checkbox, Group, Paper, SimpleGrid, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { TraceSummary } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { actionIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { RecordingBadge, recordingStateOf } from "./trace/RecordingBadge";
import { compareCount, comparePair, toggleSelection, traceCompareUrl } from "./trace/compareSelection";
import { RecordingControl } from "./trace/RecordingControl";
import { kindParam, operationLabel, traceLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "../api/timestamp";
import { useTraceList } from "./trace/useTraceList";
import { FailureAlert } from "../ui/FailureAlert";
import { UnreadableNotice } from "../ui/UnreadableNotice";

/**
 * 保存したトレースの一覧。トレースを1つずつカードにして、送信した時刻の新しいものから順に並べ、押すとそのトレースを
 * 開く。URL の kind（例: ?kind=Deployment）で、送信したオブジェクトの種類を絞る。2つ選ぶと、一覧の下に比較のボタンが
 * 浮かんで出て、並べて比べるページを開ける（docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」）。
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
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      if (list.traces.length === 0 && list.unreadable.length === 0) {
        return (
          <EmptyState>
            保存したトレースはまだありません。データを送信すると、その処理のトレースが記録されます。
          </EmptyState>
        );
      }
      if (list.traces.length === 0) {
        return <UnreadableNotice items={list.unreadable} />;
      }
      return (
        <Stack gap="sm">
          <UnreadableNotice items={list.unreadable} />
          <SelectHint count={selected.length} />
          <SimpleGrid
            component="ol"
            aria-label="トレース"
            cols={{ base: 1, sm: 2, lg: 3 }}
            spacing="sm"
            m={0}
            p={0}
            style={{ listStyle: "none" }}
          >
            {list.traces.map((t) => (
              <TraceCard
                key={t.id}
                trace={t}
                left={list.left.has(t.id)}
                selected={selected.includes(t.id)}
                selectable={selected.includes(t.id) || selected.length < compareCount}
                onToggle={() => setSelected((s) => toggleSelection(s, t.id))}
              />
            ))}
          </SimpleGrid>
          <CompareBar pair={comparePair(selected, list.traces)} />
        </Stack>
      );
  }
}

/** 比べるトレースの選び方と、いくつ選んだか。2つ選んだら、下に浮かぶボタンに任せて何も出さない。 */
function SelectHint({ count }: { count: number }) {
  if (count >= compareCount) {
    return null;
  }
  return (
    <Text
      size="sm"
      c="dimmed"
    >{`比べるトレースを${compareCount}つ選ぶと、並べて比べられます（選択中: ${count}）。`}</Text>
  );
}

/**
 * 選んだ2つを比べるページへのボタン。2つ選んだときだけ、一覧の下に浮かんで出る。一覧が画面より長いときも、画面の下に
 * 留まって見える（position: sticky）。出るときの動きは motion.css の kd-rise-in。
 */
function CompareBar({ pair }: { pair: { a: string; b: string } | undefined }) {
  if (!pair) {
    return null;
  }
  return (
    <Group justify="center" pos="sticky" bottom="var(--mantine-spacing-md)" style={{ zIndex: 1 }}>
      <Paper className="kd-surface-raised kd-rise-in" shadow="md" radius="md" px="md" py="xs" aria-label="比較">
        <Group gap="sm">
          <Text size="sm">{`${compareCount}つ選びました`}</Text>
          <Button
            leftSection={<Glyph icon={actionIcons.compare} />}
            component={Link}
            to={traceCompareUrl(pair.a, pair.b)}
            viewTransition
          >
            選んだ2つを比較する
          </Button>
        </Group>
      </Paper>
    </Group>
  );
}

interface TraceCardProps {
  trace: TraceSummary;
  /** 記録は終わったのに、結果を保存し終えていないか。 */
  left: boolean;
  selected: boolean;
  /** まだ選べるか（選んだものか、選んだ数が比べる数に満たないとき）。 */
  selectable: boolean;
  onToggle: () => void;
}

/** 1つのトレースのカード。選んだカードは、縁をアクセントの色にする。 */
function TraceCard({ trace, left, selected, selectable, onToggle }: TraceCardProps) {
  const op = operationLabel(trace.object?.operation);
  const label = traceLabel(trace);
  return (
    <Paper
      component="li"
      withBorder
      radius="md"
      p="sm"
      style={selected ? { borderColor: "var(--mantine-color-accent-filled)" } : undefined}
    >
      <Group wrap="nowrap" gap="sm" align="flex-start">
        <Checkbox
          size="xs"
          mt={3}
          aria-label={`比べる: ${label} ${formatDateTime(trace.startedAt)}`}
          checked={selected}
          disabled={!selectable}
          onChange={onToggle}
        />
        <Stack gap={4} style={{ flex: 1, minWidth: 0 }}>
          <Text size="sm" style={{ overflowWrap: "anywhere" }}>
            <Anchor component={Link} to={encodeURIComponent(trace.id)} viewTransition inherit fw={500}>
              {label}
            </Anchor>
            {op ? ` の${op}` : null}
          </Text>
          <Group gap="xs" justify="space-between" wrap="nowrap">
            <Text size="xs" c="dimmed">
              <time>{formatDateTime(trace.startedAt)}</time>
              {" ・ "}
              {trace.stepCount} ステップ
            </Text>
            <RecordingBadge state={recordingStateOf(trace.finished ? trace : undefined, left)} />
          </Group>
        </Stack>
      </Group>
    </Paper>
  );
}
