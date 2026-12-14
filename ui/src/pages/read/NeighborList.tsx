import { Anchor, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import type { StepRef } from "../trace/stepView";
import { describeStep } from "../trace/traceView";
import { neighborSteps } from "./readView";

/** 時間の順（記録した順）で、前と次のステップ。linkTo は相手のステップを開く URL を返す。 */
export function NeighborList({
  trace,
  stepId,
  linkTo,
}: {
  trace: Trace;
  stepId: string;
  linkTo: (stepId: string) => string;
}) {
  const { previous, next } = neighborSteps(trace, stepId);
  return (
    <Stack component="section" aria-label="時間の順" gap="xs">
      <Title order={3} size="h4">
        時間の順
      </Title>
      <Stack component="ul" gap={4} m={0} p={0} style={{ listStyle: "none" }}>
        <NeighborItem side="前" other={previous} linkTo={linkTo} />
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
  const label = `時間の順で${side}のステップ`;
  return (
    <Text component="li" size="sm" aria-label={label} style={{ overflowWrap: "anywhere" }}>
      <Text span inherit c="dimmed">
        {side}へ:
      </Text>{" "}
      {other ? (
        <>
          <Anchor component={Link} to={linkTo(other.id)} inherit fw={500}>
            ステップ {other.order ?? other.id}
          </Anchor>
          {other.step ? ` ${other.step.component} ${describeStep(other.step)}` : null}
        </>
      ) : (
        `${side}のステップはありません。`
      )}
    </Text>
  );
}
