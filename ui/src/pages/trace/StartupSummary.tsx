import { Alert, Anchor, Code, List, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { isStartup, startupProgress } from "./startup";
import { describeStep, formatClock } from "./traceView";

/**
 * 起動の記録で、起動がどう終わったかと、コンポーネントごとの最後のステップ。起動に失敗したとき、どの処理まで進んで
 * 落ちたかを、ステップの長い一覧を最後まで見なくても分かるようにする。起動の記録でなければ何も出さない。
 */
export function StartupSummary({ trace }: { trace: Trace }) {
  if (!isStartup(trace)) {
    return null;
  }
  const error = trace.result?.startError ?? "";
  return (
    <>
      {error === "" ? null : (
        <Alert color="danger" title="起動に失敗しました">
          <Stack gap="xs">
            <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
              {error}
            </Code>
            <Text size="sm">
              どこまで進んだかは、下の「コンポーネントごとの最後のステップ」で分かります。終了コードと最後のログは、
              <Anchor component={Link} to="/" inherit>
                全体図
              </Anchor>
              でそのコンポーネントを押すと出ます。
            </Text>
          </Stack>
        </Alert>
      )}
      <Stack component="section" aria-label="コンポーネントごとの最後のステップ" gap="xs">
        <Title order={2} size="h3">
          コンポーネントごとの最後のステップ
        </Title>
        <Text size="sm" c="dimmed">
          プロセスが途中で終わったコンポーネントは、最後のステップを通ってから、次の観測する箇所に着くまでのあいだに終わっています。
          観測する箇所を足すと、範囲を狭められます。
        </Text>
        <List size="sm" spacing={4}>
          {startupProgress(trace).map(({ component, count, last }) => (
            <List.Item key={component} style={{ overflowWrap: "anywhere" }}>
              {last ? (
                <>
                  {component}:{" "}
                  <Anchor component={Link} to={`steps/${encodeURIComponent(last.step.id)}`} inherit>
                    ステップ {last.order}
                  </Anchor>{" "}
                  <Code>{describeStep(last.step)}</Code>
                  {last.step.time ? (
                    <>
                      （<time>{formatClock(last.step.time)}</time>、全 {count} 件）
                    </>
                  ) : (
                    `（全 ${count} 件）`
                  )}
                </>
              ) : (
                `${component}: ステップを記録していません。起動する前に操作が終わったか、観測する箇所を通っていません。`
              )}
            </List.Item>
          ))}
        </List>
      </Stack>
    </>
  );
}
