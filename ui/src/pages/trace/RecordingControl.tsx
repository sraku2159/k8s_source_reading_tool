import { Anchor, Button, Group, NativeSelect, Paper, Stack, Text } from "@mantine/core";
import { useId, useState } from "react";
import { Link } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { useGoals } from "../goal/useGoals";
import { ExitedLine } from "./ExitedNote";
import { PausedRecordingNote } from "./PausedRecordingNote";
import { RecordingBadge } from "./RecordingBadge";
import { RecordingEndNote } from "./RecordingEndNote";
import { describeRecordingScope } from "./recordingScope";
import { traceUrl } from "./traceList";
import { useRecording, type RecordingStatus } from "./useRecording";
import type { FailureNotice } from "../../api/failure";
import { FailureAlert } from "../../ui/FailureAlert";

/**
 * 送信を待たずに記録を始めるボタンと、記録の途中ならその記録へのリンクと終えるボタン。kubectl など、画面の外から
 * オブジェクトを送るときに使う（TraceService.StartRecording）。置く場所に依らないよう、記録の状態はここで読む。
 * 開いているゴールがあれば、始めたトレースを入れるゴールを選べる（docs/decisions/0031-goal-store.md の「トレースを
 * ゴールに結ぶ」）。デフォルトは「ゴールに入れない」。
 */
export function RecordingControl() {
  const { status, start, stop, startError, stopError, pending } = useRecording();
  const { list } = useGoals();
  // 開いているゴールだけを選べる（閉じたゴールにはトレースを足さない）。ゴールを読めない起動のしかたでは選ぶフィールドを出さない。
  const goals = list.state === "loaded" ? list.goals.filter((g) => !g.closed) : [];
  return (
    <RecordingControlView
      status={status}
      start={start}
      stop={stop}
      error={startError ?? stopError}
      pending={pending}
      goals={goals.map((g) => ({ value: g.id, label: g.title }))}
    />
  );
}

interface RecordingControlViewProps {
  status: RecordingStatus;
  start: (goalId: string) => void;
  stop: () => void;
  /** 始めるか終えるのに失敗したときの通知。 */
  error: FailureNotice | undefined;
  /** 始めるか終える応答を待っているか。 */
  pending: boolean;
  /** 始めたトレースを入れられるゴール（開いているもの）。 */
  goals: { value: string; label: string }[];
}

/** RecordingControl の表示。記録の状態が分からないときも、始めるボタンを出す（押して失敗すれば理由を出す）。 */
function RecordingControlView({ status, start, stop, error, pending, goals }: RecordingControlViewProps) {
  const hintId = useId();
  const [goalId, setGoalId] = useState("");
  return (
    <Paper component="section" aria-label="画面の外から送るときの記録" withBorder p="sm" radius="sm">
      <Stack gap="xs">
        {status.state === "recording" ? (
          <Group justify="space-between" gap="xs">
            <Group gap="xs">
              <RecordingBadge state="recording" />
              <Anchor component={Link} to={traceUrl(status.traceId)} viewTransition size="sm">
                記録中のトレースを見る
              </Anchor>
            </Group>
            <Button
              leftSection={<Glyph icon={actionIcons.stopRecording} />}
              variant="default"
              onClick={stop}
              loading={pending}
            >
              記録を終える
            </Button>
          </Group>
        ) : (
          <Group gap="sm" align="flex-end">
            {goals.length > 0 ? (
              <NativeSelect
                label="トレースを入れるゴール"
                data={[{ value: "", label: "ゴールに入れない" }, ...goals]}
                value={goalId}
                onChange={(e) => setGoalId(e.currentTarget.value)}
              />
            ) : null}
            <Button
              leftSection={<Glyph icon={actionIcons.startRecording} />}
              onClick={() => start(goalId)}
              loading={pending}
              aria-describedby={hintId}
            >
              記録を始める
            </Button>
            <Text id={hintId} size="sm">
              kubectl など、この画面の外から送る前に押します
            </Text>
          </Group>
        )}
        {status.state === "recording" ? <ExitedLine exited={status.exited} /> : null}
        {status.state === "recording" ? <PausedRecordingNote /> : null}
        {status.state === "idle" && status.last ? <RecordingEndNote end={status.last} linkToTrace /> : null}
        <Text size="xs" c="dimmed">
          {describeRecordingScope(status)}
        </Text>
        <FailureAlert failure={error} />
      </Stack>
    </Paper>
  );
}
