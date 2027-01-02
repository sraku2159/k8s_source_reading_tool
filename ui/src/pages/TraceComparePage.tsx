import { Anchor, Button, Paper, Stack, Table, Text, Title } from "@mantine/core";
import { useState, type ComponentProps } from "react";
import { Link, useSearchParams } from "react-router";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { ComponentCell } from "../ui/ComponentCell";
import { EmptyState } from "../ui/EmptyState";
import { DisclosureGlyph, Glyph } from "../ui/Glyph";
import { actionIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { RecordingBadge, recordingStateOf } from "./trace/RecordingBadge";
import {
  compareTraces,
  differingGroups,
  isDifference,
  statusLabel,
  type CompareGroup,
  type CompareRule,
  type StepPair,
  type TraceComparison,
} from "./trace/compare";
import { compareIds } from "./trace/compareSelection";
import { isStartup } from "./trace/startup";
import { operationLabel, traceLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "../api/timestamp";
import { stepNumber } from "./trace/stepNumber";
import { describeStep, type StepRow } from "./trace/traceView";
import { useTrace } from "./trace/useTrace";
import { TraceFailure } from "./trace/TraceFailure";

/**
 * 2つのトレースを並べて比べる。URL の a と b（例: ?a=t1&b=t2）のトレースを、要件の「同じ形のトレース」の決まりで
 * 比べ、コンポーネントとステップの種類ごとの数と、違うステップを並べて出す。種類ごとの数の表は、最初は違う行だけを出し、
 * 「すべての行を出す」で同じ行と比べない行も出す（docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」）。
 */
export function TraceComparePage() {
  const [params] = useSearchParams();
  const ids = compareIds(params);
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        トレースの比較
      </Title>
      {ids ? (
        // 比べるトレースが変わったら、状態を新しくする。
        <CompareBody key={`${ids.a}\n${ids.b}`} a={ids.a} b={ids.b} />
      ) : (
        <Text size="sm">
          比べるトレースを2つ、
          <Anchor component={Link} to={traceListUrl()} inherit>
            トレースの一覧
          </Anchor>
          で選んでください。
        </Text>
      )}
    </Stack>
  );
}

/** 比べる2つのトレースのうち、読めなかった方の通知。読めないトレースの知らせには ID が出るので、どちらかはそれで分かる。 */
function SideFailure({ side, failed }: { side: "A" | "B"; failed: ComponentProps<typeof TraceFailure>["failed"] }) {
  const failure = { ...failed.failure, text: `トレース ${side}: ${failed.failure.text}` };
  return <TraceFailure failed={{ ...failed, failure }} />;
}

function CompareBody({ a, b }: { a: string; b: string }) {
  const ta = useTrace(a).trace;
  const tb = useTrace(b).trace;
  if (ta.state === "failed" || tb.state === "failed") {
    return (
      <>
        {ta.state === "failed" ? <SideFailure side="A" failed={ta} /> : null}
        {tb.state === "failed" ? <SideFailure side="B" failed={tb} /> : null}
      </>
    );
  }
  if (ta.state === "loading" || tb.state === "loading") {
    return <Loading>トレースを取得中</Loading>;
  }
  return <CompareContent a={ta.trace} b={tb.trace} comparison={compareTraces(ta.trace, tb.trace)} />;
}

function CompareContent({ a, b, comparison }: { a: Trace; b: Trace; comparison: TraceComparison }) {
  const differing = differingGroups(comparison);
  const recording = a.result === undefined || b.result === undefined;
  const { excluded } = comparison;
  return (
    <>
      <Headers a={a} b={b} />
      <Text fw={500} aria-label="比べた結果" c={comparison.same ? "success" : "mismatch"}>
        {comparison.same
          ? "ステップの種類ごとの数がすべて同じです。"
          : `数が違うステップの種類が ${differing.length} 個あります。`}
      </Text>
      {recording ? (
        <Text size="sm">記録中のトレースがあります。ステップが加わると、比べた結果も変わります。</Text>
      ) : null}
      {a.result?.interrupted || b.result?.interrupted ? (
        <Text size="sm">
          記録が途中で終わったトレースがあります。残っていないステップがあるので、同じ処理でも数が違うことがあります。
        </Text>
      ) : null}
      <Text size="sm" c="dimmed">
        ID、時刻、ステップの順序は比べず、コンポーネントとステップの種類ごとの数を比べます。controller の sync
        の繰り返しと workqueue にキーを積む処理は、1回以上あるかだけを比べます。workqueue
        で同じキーをまとめる処理と積み直す処理は、実行されるかどうかがタイミングで変わるので比べません。
        {excluded.a + excluded.b > 0
          ? `関係しない処理、関連付けられなかった処理、etcd か kube-apiserver が断った書き込み（A ${excluded.a} 件、B ${excluded.b} 件）は比べません。更新は、ほかの書き込みと重なると断られるので、断られる回数がタイミングで変わります。`
          : null}
        {isStartup(a) || isStartup(b) ? "起動の記録では、すべてのステップを比べます。" : null}
      </Text>
      <CountTable comparison={comparison} differing={differing} />
      {differing.length > 0 ? (
        <Stack component="section" aria-label="違うステップ" gap="sm">
          <Title order={2} size="h3">
            違うステップ
          </Title>
          {differing.map((g) => (
            <GroupPairs key={`${g.component}\n${g.kind}`} group={g} a={a.id} b={b.id} />
          ))}
        </Stack>
      ) : null}
      <AllGroups comparison={comparison} a={a.id} b={b.id} />
    </>
  );
}

/** すべての種類の A と B のステップ。長くなるので、押したときだけ出す。 */
function AllGroups({ comparison, a, b }: { comparison: TraceComparison; a: string; b: string }) {
  const [open, setOpen] = useState(false);
  return (
    <Stack gap="sm" align="flex-start">
      <Button
        variant="default"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        leftSection={<DisclosureGlyph open={open} />}
      >
        すべてのステップを種類ごとに並べる
      </Button>
      {open
        ? comparison.groups.map((g) => <GroupPairs key={`${g.component}\n${g.kind}`} group={g} a={a} b={b} />)
        : null}
    </Stack>
  );
}

function Headers({ a, b }: { a: Trace; b: Trace }) {
  const sides = [
    { label: "A", trace: a },
    { label: "B", trace: b },
  ];
  return (
    <Paper withBorder radius="sm">
      <Table aria-label="比べたトレース" fz="sm">
        <Table.Tbody>
          {sides.map(({ label, trace }) => {
            const op = operationLabel(trace.header?.object?.operation);
            return (
              <Table.Tr key={label}>
                <Table.Th scope="row" w={32}>
                  {label}
                </Table.Th>
                <Table.Td style={{ overflowWrap: "anywhere" }}>
                  <Anchor component={Link} to={`/traces/${encodeURIComponent(trace.id)}`} inherit>
                    {trace.id}
                  </Anchor>
                </Table.Td>
                <Table.Td style={{ overflowWrap: "anywhere" }}>
                  {traceLabel(trace.header)}
                  {op ? ` の${op}` : null}
                </Table.Td>
                <Table.Td>
                  <time>{formatDateTime(trace.header?.startedAt)}</time>
                </Table.Td>
                <Table.Td>
                  <RecordingBadge state={recordingStateOf(trace.result)} />
                </Table.Td>
              </Table.Tr>
            );
          })}
        </Table.Tbody>
      </Table>
    </Paper>
  );
}

/** 比べ方が数でない種類に添える説明。 */
const ruleNotes: Record<CompareRule, string | null> = {
  count: null,
  "at-least-once": "（1回以上あるかだけを比べる）",
  "not-compared": "（タイミングで変わるので比べない）",
};

/** 違いのある行の背景。 */
const differs = { background: "var(--mantine-color-highlight-light)" };

/** 種類ごとの数の表。最初は違う行（differing）だけを出し、押すと同じ行と比べない行も出す。 */
function CountTable({ comparison, differing }: { comparison: TraceComparison; differing: readonly CompareGroup[] }) {
  const [showAll, setShowAll] = useState(false);
  if (comparison.groups.length === 0) {
    return <EmptyState>比べるステップがありません。</EmptyState>;
  }
  const rows = showAll ? comparison.groups : differing;
  const hidden = comparison.groups.length - differing.length;
  return (
    <Stack gap="xs" align="flex-start">
      {rows.length > 0 ? (
        <Paper withBorder radius="sm" w="100%">
          <Table aria-label="ステップの種類ごとの数" fz="sm">
            <Table.Thead>
              <Table.Tr>
                <Table.Th scope="col">コンポーネント</Table.Th>
                <Table.Th scope="col">ステップの種類</Table.Th>
                <Table.Th scope="col">A</Table.Th>
                <Table.Th scope="col">B</Table.Th>
                <Table.Th scope="col">比べた結果</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {rows.map((g) => (
                <Table.Tr key={`${g.component}\n${g.kind}`} style={isDifference(g.status) ? differs : undefined}>
                  <ComponentCell name={g.component} />
                  <Table.Td style={{ overflowWrap: "anywhere" }}>
                    {g.kind || "（種類なし）"}
                    {ruleNotes[g.rule]}
                  </Table.Td>
                  <Table.Td ff="monospace">{g.a.length}</Table.Td>
                  <Table.Td ff="monospace">{g.b.length}</Table.Td>
                  <Table.Td>{statusLabel(g.status)}</Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        </Paper>
      ) : null}
      {hidden > 0 ? (
        <Button
          leftSection={<Glyph icon={actionIcons.filter} />}
          variant="default"
          aria-expanded={showAll}
          onClick={() => setShowAll((s) => !s)}
        >
          {showAll ? "違う行だけを出す" : `すべての行を出す（ほかに ${hidden} 行）`}
        </Button>
      ) : null}
    </Stack>
  );
}

/** 1つの種類の A と B のステップを、組にして横に並べる。片方にしかない違いのステップの行を目立たせる。 */
function GroupPairs({ group, a, b }: { group: CompareGroup; a: string; b: string }) {
  const title = `${group.component} ${group.kind || "（種類なし）"}`;
  return (
    <Paper withBorder radius="sm" w="100%">
      <Table aria-label={title} fz="sm" captionSide="top" layout="fixed">
        <Table.Caption style={{ textAlign: "left", padding: "4px var(--mantine-spacing-xs)" }}>
          {title}: A {group.a.length} 件、B {group.b.length} 件（{statusLabel(group.status)}）
        </Table.Caption>
        <Table.Thead>
          <Table.Tr>
            <Table.Th scope="col">A</Table.Th>
            <Table.Th scope="col">B</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {group.pairs.map((p) => (
            <Table.Tr key={pairKey(p)} style={p.differs ? differs : undefined}>
              <StepCell traceId={a} row={p.a} />
              <StepCell traceId={b} row={p.b} />
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Paper>
  );
}

const pairKey = (p: StepPair) => `${p.a?.step.id ?? ""}\n${p.b?.step.id ?? ""}`;

function StepCell({ traceId, row }: { traceId: string; row: StepRow | undefined }) {
  if (!row) {
    return <Table.Td c="dimmed">—</Table.Td>;
  }
  return (
    <Table.Td style={{ overflowWrap: "anywhere" }}>
      <Anchor
        component={Link}
        to={`/traces/${encodeURIComponent(traceId)}/steps/${encodeURIComponent(row.step.id)}`}
        inherit
      >
        {stepNumber(row.step.id)}. {describeStep(row.step)}
      </Anchor>
    </Table.Td>
  );
}
