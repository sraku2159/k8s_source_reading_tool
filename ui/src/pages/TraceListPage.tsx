import {
  Anchor,
  Button,
  Checkbox,
  Group,
  NativeSelect,
  Paper,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import { memo, useCallback, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { TraceSummary } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { actionIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { RecordingBadge, recordingStateOf } from "./trace/RecordingBadge";
import { comparePair, traceCompareUrl } from "./trace/compareSelection";
import { RecordingControl } from "./trace/RecordingControl";
import { kindParam, operationLabel, traceLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "../api/timestamp";
import { TraceDeletionModal } from "./trace/TraceDeletionModal";
import { filterTraces, selectedIds, toggleSelection, traceKinds } from "./trace/traceSelection";
import { useTraceList } from "./trace/useTraceList";
import { FailureAlert } from "../ui/FailureAlert";
import { UnreadableNotice } from "../ui/UnreadableNotice";

/**
 * 保存したトレースの一覧。トレースを1つずつカードにして、送信した時刻の新しいものから順に並べ、押すとそのトレースを
 * 開く。種類（URL の kind、例: ?kind=Deployment）と名前で絞れる。トレースを選ぶと、画面の下に操作のボタンが浮かんで出る。ちょうど2つ
 * 選ぶと、並べて比べるページを開ける（docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」）。いくつ選んでも、まとめて
 * 消せる（docs/decisions/0029-source-edit-versions.md の「トレースを手で消す」）。
 * 上には、kubectl など画面の外から送るときに記録を始めるボタンを置く（RecordingControl）。
 */
export function TraceListPage() {
  const [params, setParams] = useSearchParams();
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
      <TraceListView kind={kind} onKind={(k) => setParams(k === "" ? {} : { [kindParam]: k })} />
    </Stack>
  );
}

const noSelection: ReadonlySet<string> = new Set();

function TraceListView({ kind, onKind }: { kind: string; onKind: (kind: string) => void }) {
  const { list, reload } = useTraceList();
  const [name, setName] = useState("");
  // 絞り込みを変えたら選択を外す。見えていないトレースを選んだまま消さないため。種類は URL にあり、ブラウザの「戻る」でも変わるので、
  // 選んだときの種類と違っていたら外す。
  const [selection, setSelection] = useState({ kind, ids: noSelection });
  if (selection.kind !== kind) {
    setSelection({ kind, ids: noSelection });
  }
  const selected = selection.ids;
  const select = (ids: ReadonlySet<string>) => setSelection({ kind, ids });
  const toggle = useCallback((id: string) => setSelection((s) => ({ ...s, ids: toggleSelection(s.ids, id) })), []);
  const [deleting, setDeleting] = useState<TraceSummary[]>();
  const traces = list.state === "loaded" ? list.traces : undefined;
  const shown = useMemo(() => filterTraces(traces ?? [], { kind, name }), [traces, kind, name]);
  const chosen = selectedIds(shown, selected);
  return (
    <>
      {list.state === "loading" ? (
        <Loading>トレースを取得中</Loading>
      ) : list.state === "failed" ? (
        <FailureAlert failure={list.failure} />
      ) : (
        <Stack gap="sm">
          <UnreadableNotice items={list.unreadable} />
          {list.traces.length > 0 ? (
            <>
              <TraceFilter
                kinds={traceKinds(list.traces, kind)}
                kind={kind}
                name={name}
                onKind={onKind}
                onName={(n) => {
                  setName(n);
                  select(noSelection);
                }}
              />
              <Group gap="sm">
                <Button
                  variant="default"
                  size="xs"
                  disabled={shown.length === 0 || chosen.length === shown.length}
                  onClick={() => select(new Set(shown.map((t) => t.id)))}
                >
                  {`表示中の ${shown.length} 件をすべて選ぶ`}
                </Button>
                <Text size="sm" c="dimmed" style={{ flex: "1 1 20em" }}>
                  トレースを選ぶと、まとめて消せます。2つ選ぶと、並べて比べられます。
                </Text>
              </Group>
            </>
          ) : null}
          {shown.length > 0 ? (
            <SimpleGrid
              component="ol"
              aria-label="トレース"
              cols={{ base: 1, sm: 2, lg: 3 }}
              spacing="sm"
              m={0}
              p={0}
              style={{ listStyle: "none" }}
            >
              {shown.map((t) => (
                <TraceCard
                  key={t.id}
                  trace={t}
                  left={list.left.has(t.id)}
                  selected={selected.has(t.id)}
                  onToggle={toggle}
                />
              ))}
            </SimpleGrid>
          ) : list.traces.length > 0 ? (
            <EmptyState kind="no-match">絞り込みに当てはまるトレースはありません。</EmptyState>
          ) : list.unreadable.length === 0 ? (
            <EmptyState>
              保存したトレースはまだありません。データを送信すると、その処理のトレースが記録されます。
            </EmptyState>
          ) : null}
          <SelectionBar
            count={chosen.length}
            pair={comparePair(chosen, shown)}
            onRemove={() => setDeleting(shown.filter((t) => selected.has(t.id)))}
            onClear={() => select(noSelection)}
          />
        </Stack>
      )}
      {deleting ? (
        <TraceDeletionModal selected={deleting} onDeleted={reload} onClose={() => setDeleting(undefined)} />
      ) : null}
    </>
  );
}

/** 一覧の絞り込み。変えると、トレースの選択は外れる。 */
function TraceFilter({
  kinds,
  kind,
  name,
  onKind,
  onName,
}: {
  kinds: readonly string[];
  kind: string;
  name: string;
  onKind: (kind: string) => void;
  onName: (name: string) => void;
}) {
  return (
    <Group gap="sm" align="flex-end">
      <NativeSelect
        label="種類で絞り込む"
        data={[{ value: "", label: "すべての種類" }, ...kinds.map((k) => ({ value: k, label: k }))]}
        value={kind}
        onChange={(e) => onKind(e.currentTarget.value)}
      />
      <TextInput
        label="名前で絞り込む"
        placeholder="例: default/web、起動の記録"
        value={name}
        onChange={(e) => onName(e.currentTarget.value)}
        style={{ flex: "1 1 16em", maxWidth: "28em" }}
      />
      <Text size="xs" c="dimmed">
        絞り込みを変えると、選択は外れます。
      </Text>
    </Group>
  );
}

/**
 * 選んだトレースの操作。1つでも選ぶと、一覧の下に浮かんで出る。一覧が画面より長いときも、画面の下に留まって見える
 * （position: sticky）。出るときの動きは motion.css の kd-rise-in。pair は、ちょうど2つ選んだときの比べる組。
 */
function SelectionBar({
  count,
  pair,
  onRemove,
  onClear,
}: {
  count: number;
  pair: { a: string; b: string } | undefined;
  onRemove: () => void;
  onClear: () => void;
}) {
  if (count === 0) {
    return null;
  }
  const compareIcon = <Glyph icon={actionIcons.compare} />;
  return (
    <Group justify="center" pos="sticky" bottom="var(--mantine-spacing-md)" style={{ zIndex: 1 }}>
      <Paper
        className="kd-surface-raised kd-rise-in"
        shadow="md"
        radius="md"
        px="md"
        py="xs"
        role="group"
        aria-label="選んだトレースの操作"
      >
        <Group gap="sm">
          <Text size="sm">{`${count} 件のトレースを選んでいます`}</Text>
          {pair ? (
            <Button leftSection={compareIcon} component={Link} to={traceCompareUrl(pair.a, pair.b)} viewTransition>
              選んだ2つを比較する
            </Button>
          ) : (
            <Button leftSection={compareIcon} disabled>
              ちょうど2つ選ぶと比較できます
            </Button>
          )}
          <Button leftSection={<Glyph icon={actionIcons.remove} />} color="danger" variant="light" onClick={onRemove}>
            消す前の確認を開く
          </Button>
          <Button variant="default" onClick={onClear}>
            選択を外す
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
  onToggle: (id: string) => void;
}

/**
 * 1つのトレースのカード。選んだカードは、縁をアクセントの色にする。数百件あっても、選ぶたびに全部を描き直さないよう、変わったカードだけを
 * 描き直す（memo）。
 */
const TraceCard = memo(function TraceCard({ trace, left, selected, onToggle }: TraceCardProps) {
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
          aria-label={`選ぶ: ${label} ${formatDateTime(trace.startedAt)}`}
          checked={selected}
          onChange={() => onToggle(trace.id)}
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
});
