import { Anchor, Code, Paper, Stack, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";
import type { Access, CorrelationKey } from "../../gen/trace/v1/trace_pb";
import type { StepValuesState } from "./stepValues";
import { describeBasis, type StepLinkView, type StepView } from "./stepView";
import { formatClock } from "../../api/timestamp";
import { stepNumber } from "./stepNumber";
import { describeAccessSource, describeAccessTarget, describeStep } from "./traceView";
import { FailureAlert } from "../../ui/FailureAlert";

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
  if (other.access) {
    return <AccessLinkItem link={link} access={other.access} />;
  }
  const side = link.direction === "from" ? "前のステップ" : "次のステップ";
  const name = `ステップ ${stepNumber(other.id)}`;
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

/**
 * 関連付けの相手が Service へのアクセスのときの1件。アクセスはソースの位置を持たないので開けない。トレースのページの
 * アクセスの行と同じく、時刻、元の宛先と書き換えた先、送り元、観測したコンポーネントを出す。
 */
function AccessLinkItem({ link, access }: { link: StepLinkView; access: Access }) {
  const side = link.direction === "from" ? "前のアクセス" : "次のアクセス";
  const target = describeAccessTarget(access);
  const source = describeAccessSource(access);
  return (
    <Paper component="li" aria-label={`${side} ${target}`} withBorder p="xs" radius="sm">
      <Text size="sm" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed">
          {side}:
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
        {`（${access.component} で観測`}
        {link.rule ? `、ルール ${link.rule}` : ""}
        {"）"}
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
      return <FailureAlert failure={values.failure} />;
    case "loaded":
      return null;
  }
}
