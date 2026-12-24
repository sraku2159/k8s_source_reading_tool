import { Anchor, Code, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Access } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import type { StepRef } from "../trace/stepView";
import { stepNumber } from "../trace/stepNumber";
import { formatClock } from "../../api/timestamp";
import { describeAccessSource, describeAccessTarget, describeStep } from "../trace/traceView";
import { neighborAccesses, neighborSteps } from "./readView";

/**
 * 処理の流れの順で、前と次のステップと、そのあいだに観測した Service へのアクセス。アクセスはソースの位置を
 * 持たないので開けず、時刻と宛先だけを出す。linkTo は相手のステップを開く URL を返す。
 */
export function NeighborList({
  trace,
  stepId,
  showUnrelated = false,
  linkTo,
}: {
  trace: Trace;
  stepId: string;
  /** 関係しない処理も並べるか（トレースのページの「関係しない処理も出す」と同じ）。 */
  showUnrelated?: boolean;
  linkTo: (stepId: string) => string;
}) {
  const { previous, next } = neighborSteps(trace, stepId, showUnrelated);
  const accesses = neighborAccesses(trace, stepId, showUnrelated);
  return (
    <Stack component="section" aria-label="処理の流れの順" gap="xs">
      <Title order={3} size="h4">
        処理の流れの順
      </Title>
      <Stack component="ul" gap={4} m={0} p={0} style={{ listStyle: "none" }}>
        <NeighborItem side="前" other={previous} linkTo={linkTo} />
        {accesses.before.map((a) => (
          <AccessItem key={a.id} side="前" access={a} />
        ))}
        {accesses.after.map((a) => (
          <AccessItem key={a.id} side="後" access={a} />
        ))}
        <NeighborItem side="次" other={next} linkTo={linkTo} />
      </Stack>
    </Stack>
  );
}

function NeighborItem({
  side,
  other,
  linkTo,
}: {
  side: "前" | "次";
  other: StepRef | undefined;
  linkTo: (stepId: string) => string;
}) {
  const label = `処理の流れの順で${side}のステップ`;
  return (
    <Text component="li" size="sm" aria-label={label} style={{ overflowWrap: "anywhere" }}>
      <Text span inherit c="dimmed">
        {side}へ:
      </Text>{" "}
      {other ? (
        <>
          <Anchor component={Link} to={linkTo(other.id)} inherit fw={500}>
            ステップ {stepNumber(other.id)}
          </Anchor>
          {other.step ? ` ${other.step.component} ${describeStep(other.step)}` : null}
        </>
      ) : (
        `${side}のステップはありません。`
      )}
    </Text>
  );
}

/** 前後のステップのあいだに観測したアクセスの1行。side は、このステップの前か後か。 */
function AccessItem({ side, access }: { side: "前" | "後"; access: Access }) {
  const target = describeAccessTarget(access);
  const source = describeAccessSource(access);
  return (
    <Text component="li" size="sm" aria-label={`このステップの${side}のアクセス`} style={{ overflowWrap: "anywhere" }}>
      <Text span inherit c="dimmed">
        このステップの{side}のアクセス:
      </Text>{" "}
      {access.time ? (
        <>
          <Text span inherit c="dimmed" ff="monospace">
            <time>{formatClock(access.time)}</time>
          </Text>{" "}
        </>
      ) : null}
      <Code>{target}</Code>
      {source ? ` 送り元 ${source}` : ""}
      {`（${access.component} で観測）`}
    </Text>
  );
}
