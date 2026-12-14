import { Alert, Anchor, Code, Paper, Stack, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { CorrelationKey } from "../../gen/trace/v1/trace_pb";
import type { StepValuesState } from "./stepValues";
import { describeBasis, type StepLinkView, type StepView } from "./stepView";
import { describeStep } from "./traceView";

/** ステップのページと読む画面で使う部品。 */

/** ステップの中の1区切り（関連付け、関数の流れ）。 */
export function StepSection({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Stack component="section" aria-label={label} gap="xs">
      <Title order={3} size="h4">
        {label}
      </Title>
      {children}
    </Stack>
  );
}

/** ほかのステップとの関連付けの一覧。linkTo は相手のステップを開く URL を返す。 */
export function StepLinks({ view, linkTo }: { view: StepView; linkTo: (stepId: string) => string }) {
  return (
    <StepSection label="関連付け">
      {view.recording ? (
        <Text size="sm">関連付けは、記録が完了したときに決まります。</Text>
      ) : view.links.length === 0 ? (
        <Text size="sm">
          {view.uncorrelated
            ? "このステップは、ほかのステップと関連付けられませんでした。"
            : "ほかのステップとの関連付けはありません。"}
        </Text>
      ) : (
        <Stack component="ul" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
          {view.links.map((link, i) => (
            <LinkItem key={i} link={link} linkTo={linkTo} />
          ))}
        </Stack>
      )}
    </StepSection>
  );
}

function LinkItem({ link, linkTo }: { link: StepLinkView; linkTo: (stepId: string) => string }) {
  const { other } = link;
  const side = link.direction === "from" ? "前のステップ" : "次のステップ";
  const name = `ステップ ${other.order ?? other.id}`;
  return (
    <Paper component="li" aria-label={`${side} ${name}`} withBorder p="xs" radius="sm">
      <Text size="sm" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed">
          {side}:
        </Text>{" "}
        <Anchor component={Link} to={linkTo(other.id)} inherit fw={500}>
          {name}
        </Anchor>
        {other.step ? ` ${other.step.component} ${describeStep(other.step)}` : "（トレースにないステップ）"}
        {link.rule ? `（ルール ${link.rule}）` : null}
      </Text>
      <BasisList label="根拠" basis={link.basis} />
    </Paper>
  );
}

/** 関連付けのキーの、種類と値の並び。 */
export function BasisList({ label, basis }: { label: string; basis: readonly CorrelationKey[] }) {
  return (
    <Stack component="ul" aria-label={label} gap={2} mt={4} mb={0} pl="md">
      {basis.flatMap(describeBasis).map((part, i) => (
        <Text component="li" size="sm" key={i} style={{ overflowWrap: "anywhere" }}>
          {part.label}: <Code>{part.value}</Code>
        </Text>
      ))}
    </Stack>
  );
}

/** 値の読み込みの状態の一言。読めたときは、値を出す側が中身を出すので何も出さない。 */
export function ValuesNote({ values }: { values: StepValuesState }) {
  switch (values.state) {
    case "loading":
      return (
        <Text size="sm" c="dimmed">
          引数とローカル変数を読んでいます。
        </Text>
      );
    case "recording":
      return (
        <Text size="sm" c="dimmed">
          引数とローカル変数は、記録が完了してから見られます。
        </Text>
      );
    case "none":
      return (
        <Text size="sm" c="dimmed">
          このステップには、引数とローカル変数が記録されていません。
        </Text>
      );
    case "failed":
      return <Alert color="danger">{values.message}</Alert>;
    case "loaded":
      return null;
  }
}
