import { Alert, Button, Fieldset, Group, NativeSelect, Paper, Stack, Text } from "@mantine/core";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { useFetched } from "../../api/loadable";
import type { Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { AppModal } from "../../ui/AppModal";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { shortFunction } from "../../api/functionName";
import { traceLabel } from "../trace/traceList";
import { formatDateTime } from "../../api/timestamp";
import { describeTraceError } from "../trace/traceView";
import { stepNumber } from "../trace/stepNumber";
import type { SubgoalEdit } from "./goals";
import { makeStepRange } from "./stepRange";
import { moveRange, newestTrace, rangeChoices, type SubgoalDraft } from "./subgoalDrafts";
import { useSubgoalDraft } from "./useSubgoalDraft";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * サブゴールの下書き（docs/decisions/0023-goal-driven-reading.md の 1）。ゴールに結んだトレースから1つを選び（一番新しく
 * 送ったものを初めから選んでおく）、下書きを作る。下書きの各項目は、範囲の始まりと終わりのステップを出し、モーダルで
 * ずらせる。「サブゴールにする」で、サブゴールの入力フォームをこの下書きで置き換える（サブゴールがあれば先に確かめる）。置き換えた
 * 中身は、ほかの入力と一緒に「保存する」で残す。
 */
export function SubgoalDraftTools({
  traceIds,
  subgoalCount,
  onApply,
}: {
  traceIds: readonly string[];
  subgoalCount: number;
  onApply: (subgoals: SubgoalEdit[]) => void;
}) {
  return (
    <Fieldset legend="トレースから下書きする" variant="unstyled">
      {traceIds.length === 0 ? (
        <EmptyState kind="reason">
          このゴールに結んだトレースはまだありません。このゴールでデータを送ると、そのトレースから下書きできます。
        </EmptyState>
      ) : (
        <DraftFromTraces traceIds={traceIds} subgoalCount={subgoalCount} onApply={onApply} />
      )}
    </Fieldset>
  );
}

/** ゴールに結んだトレースの要約。一覧（ListTraces）にないトレース（消したもの、読めないものなど）は選べない。 */
function useGoalTraces(traceIds: readonly string[]) {
  const { traces } = useApi();
  const key = traceIds.join("\u0000");
  const fetch = useCallback(
    (signal: AbortSignal) =>
      traces.listTraces({}, { signal }).then((res) => {
        const ids = new Set(key.split("\u0000"));
        return { traces: res.traces.filter((t) => ids.has(t.id)) };
      }),
    [traces, key],
  );
  return useFetched(key, fetch, (err) => describeTraceError("トレースの一覧の取得", err));
}

function DraftFromTraces({
  traceIds,
  subgoalCount,
  onApply,
}: {
  traceIds: readonly string[];
  subgoalCount: number;
  onApply: (subgoals: SubgoalEdit[]) => void;
}) {
  const list = useGoalTraces(traceIds);
  const [picked, setPicked] = useState<string>();
  // 押すたびに数を増やし、同じトレースでも下書きを作り直す。
  const [drafting, setDrafting] = useState<{ traceId: string; round: number }>();
  if (list.state === "loading") {
    return <Loading>トレースの一覧を読んでいます</Loading>;
  }
  if (list.state === "failed") {
    return <FailureAlert failure={list.failure} />;
  }
  if (list.traces.length === 0) {
    return (
      <EmptyState kind="reason">このゴールに結んだトレースは、消したか読めないため、一覧にありません。</EmptyState>
    );
  }
  const traceId = picked ?? newestTrace(list.traces)?.id ?? "";
  return (
    <Stack gap="xs">
      <Group align="flex-end" gap="xs">
        <NativeSelect
          label="下書きに使うトレース"
          data={list.traces.map((t) => ({
            value: t.id,
            label: `${traceLabel(t)}（${formatDateTime(t.startedAt)}）`,
          }))}
          value={traceId}
          onChange={(e) => setPicked(e.currentTarget.value)}
          style={{ flex: 1 }}
        />
        <Button
          leftSection={<Glyph icon={actionIcons.draft} />}
          variant="default"
          onClick={() => setDrafting((d) => ({ traceId, round: (d?.round ?? 0) + 1 }))}
        >
          下書きを作る
        </Button>
      </Group>
      {drafting ? (
        <DraftList
          key={`${drafting.traceId}.${drafting.round}`}
          traceId={drafting.traceId}
          subgoalCount={subgoalCount}
          onApply={(subgoals) => {
            onApply(subgoals);
            setDrafting(undefined);
          }}
          onCancel={() => setDrafting(undefined)}
        />
      ) : null}
    </Stack>
  );
}

/** 下書きを、サブゴールの入力フォームに入れる形にする。説明はサブゴールのメモに入れ、範囲は trace のステップにする。 */
export function draftsToSubgoals(trace: Trace, drafts: readonly SubgoalDraft[]): SubgoalEdit[] {
  return drafts.map((d) => ({
    title: d.title,
    done: false,
    note: d.description,
    steps: makeStepRange(trace, d.from, d.to),
  }));
}

function DraftList({
  traceId,
  subgoalCount,
  onApply,
  onCancel,
}: {
  traceId: string;
  subgoalCount: number;
  onApply: (subgoals: SubgoalEdit[]) => void;
  onCancel: () => void;
}) {
  const result = useSubgoalDraft(traceId);
  if (result.state === "loading") {
    return <Loading>下書きを作っています</Loading>;
  }
  if (result.state === "failed") {
    return <FailureAlert failure={result.failure} />;
  }
  if (result.drafts.length === 0) {
    return <EmptyState kind="reason">このトレースには、下書きにできる処理がありません。</EmptyState>;
  }
  return (
    <EditableDrafts
      trace={result.trace}
      initial={result.drafts}
      subgoalCount={subgoalCount}
      onApply={(drafts) => onApply(draftsToSubgoals(result.trace, drafts))}
      onCancel={onCancel}
    />
  );
}

function EditableDrafts({
  trace,
  initial,
  subgoalCount,
  onApply,
  onCancel,
}: {
  trace: Trace;
  initial: SubgoalDraft[];
  subgoalCount: number;
  onApply: (drafts: SubgoalDraft[]) => void;
  onCancel: () => void;
}) {
  const [drafts, setDrafts] = useState(initial);
  const [adjusting, setAdjusting] = useState<number>();
  const [confirming, setConfirming] = useState(false);
  const label = labeler(trace);
  return (
    <Stack gap="xs">
      <Text size="sm" c="dimmed">
        下書き {drafts.length} 件。範囲は、読む画面で今のサブゴールを決めるのに使います。
      </Text>
      <Stack component="ol" aria-label="サブゴールの下書き" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
        {drafts.map((d, i) => (
          <Paper component="li" key={i} withBorder p="xs" radius="md">
            <Group justify="space-between" align="flex-start" wrap="nowrap" gap="xs">
              <Stack gap={2} style={{ flex: 1, minWidth: 0 }}>
                <Text fw={600}>{d.title}</Text>
                <Text size="sm">{d.description}</Text>
                <Text size="xs" c="dimmed">
                  始まり: {label(d.from)} ／ 終わり: {label(d.to)}
                </Text>
              </Stack>
              <Button
                leftSection={<Glyph icon={actionIcons.adjust} size="small" />}
                variant="subtle"
                size="xs"
                // 説明が長くても、ボタンを縮めて文字を切らない（縮むのは左の説明の側）。
                style={{ flexShrink: 0 }}
                aria-label={`下書き ${i + 1} の範囲を調整する`}
                onClick={() => setAdjusting(i)}
              >
                範囲を調整する
              </Button>
            </Group>
          </Paper>
        ))}
      </Stack>
      {adjusting === undefined ? null : (
        <RangeModal
          draft={drafts[adjusting]}
          choices={rangeChoices(trace, drafts, adjusting)}
          label={label}
          onClose={() => setAdjusting(undefined)}
          onChoose={(from, to) => {
            setDrafts(moveRange(trace, drafts, adjusting, from, to));
            setAdjusting(undefined);
          }}
        />
      )}
      {confirming ? (
        <Alert color="warning" aria-label="サブゴールを置き換える">
          <Stack gap="xs">
            <Text size="sm">
              今のサブゴール {subgoalCount} 件を、この下書き {drafts.length}{" "}
              件で置き換えます。「保存する」を押すまでは保存されません。
            </Text>
            <Group gap="xs">
              <Button color="danger" size="xs" onClick={() => onApply(drafts)}>
                置き換える
              </Button>
              <Button variant="default" size="xs" onClick={() => setConfirming(false)}>
                置き換えない
              </Button>
            </Group>
          </Stack>
        </Alert>
      ) : (
        <Group gap="xs">
          <Button onClick={() => (subgoalCount > 0 ? setConfirming(true) : onApply(drafts))}>サブゴールにする</Button>
          <Button variant="default" onClick={onCancel}>
            下書きを捨てる
          </Button>
        </Group>
      )}
    </Stack>
  );
}

/** ステップの ID から、一覧に出す短い名前（「#12 etcd: mvcc.(*storeTxnWrite).put」）を作る関数。 */
function labeler(trace: Trace) {
  const steps = new Map(trace.steps.map((s) => [s.id, s]));
  return (id: string) => {
    const step = steps.get(id);
    return step ? `#${stepNumber(id)} ${step.component}: ${shortFunction(step.function)}` : id;
  };
}

/** 下書き1つの範囲を調整するモーダル。選べるのは前後の下書きの範囲までのステップ（rangeChoices）。 */
function RangeModal({
  draft,
  choices,
  label,
  onClose,
  onChoose,
}: {
  draft: SubgoalDraft;
  choices: readonly Step[];
  label: (id: string) => string;
  onClose: () => void;
  onChoose: (from: string, to: string) => void;
}) {
  const [from, setFrom] = useState(draft.from);
  const [to, setTo] = useState(draft.to);
  const data = choices.map((c) => ({ value: c.id, label: label(c.id) }));
  const position = (id: string) => choices.findIndex((c) => c.id === id);
  const [start, end] = [position(from), position(to)].sort((a, b) => a - b);
  return (
    <AppModal opened title={`「${draft.title}」の範囲`} onClose={onClose}>
      <Text size="sm">{draft.description}</Text>
      <NativeSelect
        label="始まりのステップ"
        data={data}
        value={from}
        onChange={(e) => setFrom(e.currentTarget.value)}
      />
      <NativeSelect label="終わりのステップ" data={data} value={to} onChange={(e) => setTo(e.currentTarget.value)} />
      <Stack component="ol" aria-label="範囲のステップ" gap={2} m={0} p={0} style={{ listStyle: "none" }}>
        {choices.map((c, i) => (
          <Text
            component="li"
            key={c.id}
            size="xs"
            c={i >= start && i <= end ? undefined : "dimmed"}
            fw={i >= start && i <= end ? 600 : undefined}
            style={{ fontFamily: "var(--mantine-font-family-monospace)" }}
          >
            {label(c.id)}
          </Text>
        ))}
      </Stack>
      <Group gap="xs">
        <Button onClick={() => onChoose(from, to)}>この範囲にする</Button>
        <Button variant="default" onClick={onClose}>
          やめる
        </Button>
      </Group>
    </AppModal>
  );
}
