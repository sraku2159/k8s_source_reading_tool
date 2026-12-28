import { Alert, Anchor, Code, List, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { isStartup, startupProgress } from "./startup";
import { formatClock } from "../../api/timestamp";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { stepNumber } from "./stepNumber";
import { describeStep } from "./traceView";

/**
 * 起動の記録で、起動がどう終わったかと、コンポーネントごとの最後のステップ。起動に失敗したとき、どの処理まで進んで
 * 落ちたかを、ステップの長い一覧を最後まで見なくても分かるようにする。起動の記録でなければ何も出さない。
 */
export function StartupSummary({ trace }: { trace: Trace }) {
  if (!isStartup(trace)) {
    return null;
  }
  const recording = trace.result === undefined;
  const interrupted = trace.result?.interrupted ?? false;
  const error = trace.result?.startError ?? "";
  return (
    <>
      {error === "" ? null : (
        <Alert color="danger" title="起動に失敗しました">
          <Stack gap="xs">
            <Text size="sm">
              起動の途中でエラーが起きました。原因は「元のエラーを見る」で確かめられます。どこまで進んだかは、下の「コンポーネントごとの最後のステップ」で分かります。このあと起動し直していなければ、
              <Anchor component={Link} to="/" inherit>
                全体図
              </Anchor>
              でそのコンポーネントを押すと、最後のログと、プロセスが終わっていれば終了コードも見られます。
            </Text>
            <ErrorDetail text={error} />
          </Stack>
        </Alert>
      )}
      <Stack component="section" aria-label="コンポーネントごとの最後のステップ" gap="xs">
        <Title order={2} size="h3">
          コンポーネントごとの最後のステップ
        </Title>
        <Text size="sm" c="dimmed">
          {recording
            ? "記録の途中なので、ステップが加わると変わります。"
            : "記録のあいだにプロセスが終わったコンポーネントは、最後のステップを通ってから、次の観測する箇所に着くまでのあいだに終わったとみられます。観測する箇所を足すと、範囲を狭められます。起動の途中で記録を終えたときは、そのあとに進んだ分は残っていません。"}
          {interrupted && error === "" ? "この記録は途中で終わったので、起動がどう終わったかも残っていません。" : null}
        </Text>
        <List size="sm" spacing={4}>
          {startupProgress(trace).map(({ component, count, last, lost }) => (
            <List.Item key={component} style={{ overflowWrap: "anywhere" }}>
              {last ? (
                <>
                  {component}:{" "}
                  <Anchor component={Link} to={`steps/${encodeURIComponent(last.id)}`} inherit>
                    ステップ {stepNumber(last.id)}
                  </Anchor>{" "}
                  <Code>{describeStep(last)}</Code>
                  {last.time ? (
                    <>
                      （<time>{formatClock(last.time)}</time>、全 {count} 件）
                    </>
                  ) : (
                    `（全 ${count} 件）`
                  )}
                  {lost ? " 取りこぼしたイベントがあるので、記録したステップより先に進んでいたかもしれません。" : null}
                </>
              ) : recording ? (
                `${component}: まだステップを記録していません。`
              ) : interrupted ? (
                `${component}: ステップを記録していません。記録が終わったあとに、観測する箇所を通ったのかもしれません。`
              ) : (
                `${component}: ステップを記録していません。起動する前に操作が終わったか、追跡を始められなかったか、観測する箇所を通っていません。`
              )}
            </List.Item>
          ))}
        </List>
      </Stack>
    </>
  );
}
