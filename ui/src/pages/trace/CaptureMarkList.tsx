import { Anchor, Code, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { captureUrl } from "../capture/captures";
import { formatDuration } from "../../api/duration";
import { shortFunction } from "../../api/functionName";
import { deletionsByCapture, describeDeletion, describeSkipReason, groupSkips } from "./captureMarks";
import { formatClock } from "../../api/timestamp";
import { type TraceView } from "./traceView";

/**
 * 記録の途中に、詳しく記録する関数の入口で取ったスナップショットと、取らなかった入口。スナップショットは開いて
 * goroutine とスタックと値を見られ、同じ呼び出しを観測したステップがあれば、そのステップへも移れる。消したスナップショットは
 * 開けないので、開くリンクの代わりに、いつ、なぜ消したかを出す。
 * どちらも記録が終わったときに決まるので、記録の途中と、どちらもないときは出さない。
 */
export function CaptureMarkList({ trace, view }: { trace: Trace; view: TraceView }) {
  const captures = trace.result?.captures ?? [];
  const skips = groupSkips(trace.result?.captureSkips ?? []);
  const deletions = deletionsByCapture(trace.captureDeletions);
  if (captures.length === 0 && skips.length === 0) {
    return null;
  }
  const orderOf = (stepId: string) => view.rows.find((r) => r.step.id === stepId)?.order;
  return (
    <Stack component="section" aria-label="関数の入口で取ったスナップショット" gap="xs">
      <Title order={2} size="h3">
        関数の入口で取ったスナップショット
      </Title>
      {captures.length > 0 ? (
        <Paper withBorder radius="sm">
          <ol style={{ listStyle: "none", margin: 0, padding: 0 }}>
            {captures.map((c, i) => {
              const order = c.step ? orderOf(c.step) : undefined;
              const deletion = deletions.get(c.capture);
              return (
                <Text
                  component="li"
                  size="sm"
                  key={c.capture}
                  aria-label={`関数の入口のスナップショット ${c.capture}`}
                  px="sm"
                  py={4}
                  style={{
                    overflowWrap: "anywhere",
                    borderTop: i === 0 ? undefined : "1px solid var(--mantine-color-default-border)",
                  }}
                >
                  {c.at ? (
                    <Text span size="xs" c="dimmed" ff="monospace">
                      <time>{formatClock(c.at)}</time>{" "}
                    </Text>
                  ) : null}
                  {c.component} の <Code title={c.function}>{shortFunction(c.function)}</Code>
                  {" ・ goroutine "}
                  {c.goroutine.toString()}
                  {" ・ "}止めた時間 {formatDuration(c.paused)}{" "}
                  {deletion ? (
                    <Text span inherit c="dimmed">
                      {describeDeletion(deletion)}
                    </Text>
                  ) : (
                    <Anchor
                      component={Link}
                      to={captureUrl(c.capture)}
                      aria-label={`スナップショット ${c.capture} の goroutine を見る`}
                      inherit
                    >
                      goroutine を見る
                    </Anchor>
                  )}
                  {order !== undefined ? (
                    <>
                      {" ・ "}
                      <Anchor component={Link} to={`steps/${encodeURIComponent(c.step)}`} inherit>
                        ステップ {order}
                      </Anchor>
                    </>
                  ) : null}
                </Text>
              );
            })}
          </ol>
        </Paper>
      ) : (
        <Text size="sm">スナップショットは取っていません。</Text>
      )}
      {skips.length > 0 ? (
        <>
          <Text size="sm" c="dimmed">
            関数が呼ばれたのに、スナップショットを取らなかった回数です。
          </Text>
          <Stack component="ul" aria-label="スナップショットを取らなかった入口" gap={2} m={0} pl="md">
            {skips.map((s) => (
              <Text component="li" size="sm" key={`${s.component}\n${s.function}\n${s.reason}`}>
                {s.component} の <Code title={s.function}>{shortFunction(s.function)}</Code>: {s.count} 回。
                {describeSkipReason(s.reason)}
              </Text>
            ))}
          </Stack>
        </>
      ) : null}
    </Stack>
  );
}
