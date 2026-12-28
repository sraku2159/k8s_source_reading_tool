import { Alert, Anchor, Button, Group, List, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { SubmitObjectResponse } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { traceListUrl, traceUrl } from "../trace/traceList";
import type { RecordingStatus } from "../trace/useRecording";
import { ExitedLine } from "../trace/ExitedNote";
import { SubmittingView } from "./SubmittingView";
import { FactList } from "../../ui/FactList";
import { describeRecordingFailure, kindLabel, operations, type Operation } from "./submit";
import type { Submission, SubmittedManifest } from "./useSubmission";
import { FailureText } from "../../ui/FailureAlert";

/**
 * 送信の進み具合と結果。記録を始められなかったときは理由と、同じマニフェストを記録なしで送り直すボタンを出す。
 * 送り終えたら、送ったオブジェクトとトレースへのリンクを出す。
 */
export function SubmissionView({
  submission,
  recording,
  resendWithoutRecording,
}: {
  submission: Submission;
  recording: RecordingStatus;
  resendWithoutRecording: (submitted: SubmittedManifest) => void;
}) {
  switch (submission.state) {
    case "idle":
      return null;
    case "submitting":
      return <SubmittingView />;
    case "failed":
      return (
        <Alert color="danger" aria-label="送信の失敗">
          <Stack gap="xs">
            <Text component="div" size="sm">
              <FailureText failure={submission.failure} />
            </Text>
            {submission.recording ? (
              <Text size="sm" aria-label="失敗した送信の記録">
                この送信のために始めた記録（
                <Anchor component={Link} to={traceUrl(submission.recording.traceId)} inherit>
                  トレース {submission.recording.traceId}
                </Anchor>
                ）{submission.recording.note}
              </Text>
            ) : null}
            <EvictedCaptures ids={submission.evicted} />
          </Stack>
        </Alert>
      );
    case "notRecorded":
      return (
        <Alert color="danger" aria-label="記録を始められなかった">
          <Stack gap="xs">
            <Text size="sm" fw={600}>
              記録を始められなかったので、送信しませんでした。
            </Text>
            <List size="sm" aria-label="記録を始められなかった理由">
              {submission.failures.map((f, i) => (
                <List.Item key={i}>{describeRecordingFailure(f)}</List.Item>
              ))}
            </List>
            <ErrorDetail text={submission.detail} />
            <EvictedCaptures ids={submission.evicted} />
            {/* 送った同じマニフェストを、記録なしで送り直す。エディタの今の中身ではない（送ったものと理由を対にするため）。 */}
            <Group gap="sm">
              <Text size="sm">記録しないで送ると、この送信のトレースは残りません。</Text>
              <Button
                leftSection={<Glyph icon={actionIcons.send} />}
                variant="default"
                onClick={() => resendWithoutRecording(submission.submitted)}
              >
                記録なしで送る
              </Button>
            </Group>
          </Stack>
        </Alert>
      );
    case "done":
      return (
        <SubmitResult
          operation={submission.operation}
          withoutRecording={submission.withoutRecording}
          result={submission.result}
          recording={recording}
        />
      );
  }
}

/** 記録を始める前に、空きを作るために消したスナップショット ids。送信に失敗しても、消したものは戻らないので出す。 */
function EvictedCaptures({ ids }: { ids: readonly string[] }) {
  return ids.length > 0 ? (
    <Text size="sm" aria-label="上限のため消したスナップショット">
      スナップショットの空きが足りなかったので、記録を始める前に、ゴールに結んでいない古いスナップショットを{" "}
      {ids.length} 個消しました（{ids.join("、")}）。
    </Text>
  ) : null;
}

function SubmitResult({
  operation,
  withoutRecording,
  result,
  recording,
}: {
  operation: Operation;
  withoutRecording: boolean;
  result: SubmitObjectResponse;
  recording: RecordingStatus;
}) {
  const done = operations.find((op) => op.value === operation)?.done ?? operation;
  return (
    <Paper component="section" aria-label="送信の結果" withBorder p="sm" radius="sm">
      <Stack gap="sm">
        <Title order={2} size="h3">
          {done}
        </Title>
        {withoutRecording ? (
          <Text size="sm" c="dimmed">
            記録なしで送ったので、この送信のトレースはありません。
          </Text>
        ) : null}
        <EvictedCaptures ids={result.evictedCaptures} />
        <FactList
          monospace
          facts={[
            { label: "種類", value: result.kind ? kindLabel(result.kind) : "" },
            { label: "namespace", value: result.namespace || "（なし）" },
            { label: "名前", value: result.name },
            { label: "uid", value: result.uid },
            { label: "resourceVersion", value: result.resourceVersion },
          ]}
        />
        {!withoutRecording && recording.state === "recording" ? <ExitedLine exited={recording.exited} /> : null}
        {/* 送信とトレースの対応は応答にないので、記録の途中ならそのトレースを、そうでなければ送信した種類で絞った
            トレースの一覧を開く。送信の直後は、送信で始まった記録の途中のはず。 */}
        {withoutRecording ? null : (
          <Group gap="md">
            {recording.state === "recording" ? (
              <Anchor component={Link} to={traceUrl(recording.traceId)} size="sm">
                記録中のトレースを見る
              </Anchor>
            ) : null}
            <Anchor component={Link} to={traceListUrl(result.kind?.kind)} size="sm">
              この種類のトレースを見る
            </Anchor>
          </Group>
        )}
      </Stack>
    </Paper>
  );
}
