import { Anchor, Button, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { FailureAlert } from "../../ui/FailureAlert";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { readUrl } from "../read/readView";
import { traceUrl } from "../trace/traceList";
import type { Recording } from "../trace/useRecording";
import { doneCount, doneStages, goalStage, goalStages, nextToRead, recordingIn, type GoalStage } from "./goalStage";
import { goalSubmitUrl, type GoalEdits } from "./goals";
import { StepGuide, type GuideStep } from "./StepGuide";
import type { FirstSteps } from "./useFirstSteps";

interface GoalProgressProps {
  goal: Goal;
  /** ゴールのページのフォームの、まだ保存していない中身。 */
  edits: GoalEdits;
  firstSteps: FirstSteps;
  recording: Recording;
  /** 結論の入力にフォーカスを移す。 */
  onConclude: () => void;
}

/**
 * ゴールのページの進み具合。いましていることと、次に押すボタンを出す（docs/decisions/0023-goal-driven-reading.md の 1）。
 * 記録は、YAML を送るか、「記録を始める」を押してから kubectl などで送る。どちらのトレースもこのゴールに入る。
 */
export function GoalProgress({ goal, edits, firstSteps, recording, onConclude }: GoalProgressProps) {
  const { status, start, stop, startError, stopError, pending } = recording;
  const traceId = status.state === "recording" ? status.traceId : undefined;
  const here = recordingIn(goal.traces, status);
  const stage = goalStage(goal, edits, here);
  return (
    <Paper component="section" aria-labelledby="goal-progress-heading" withBorder p="md" radius="sm">
      <Stack gap="sm">
        <Title order={2} size="h4" id="goal-progress-heading">
          このゴールの進み具合
        </Title>
        <StepGuide label="このゴールの進み具合" steps={progressSteps(stage, goal, edits, here)} />
        <Group>
          {stage === "read" ? <NextSubgoal edits={edits} firstSteps={firstSteps} /> : null}
          {stage === "conclude" ? (
            <Button leftSection={<Glyph icon={actionIcons.edit} />} onClick={onConclude}>
              結論を書く
            </Button>
          ) : null}
          {stage === "closed" ? null : (
            <Button
              component={Link}
              to={goalSubmitUrl(goal.id)}
              variant={stage === "record" && !here ? "filled" : "default"}
              leftSection={<Glyph icon={actionIcons.send} />}
            >
              このゴールの YAML を送る
            </Button>
          )}
          {stage === "closed" ? null : traceId === undefined ? (
            <Button
              variant="default"
              leftSection={<Glyph icon={actionIcons.startRecording} />}
              onClick={() => start(goal.id)}
              loading={pending}
            >
              記録を始める
            </Button>
          ) : (
            <Button
              variant={here ? "filled" : "default"}
              leftSection={<Glyph icon={actionIcons.stopRecording} />}
              onClick={stop}
              loading={pending}
            >
              記録を終える
            </Button>
          )}
        </Group>
        {traceId !== undefined && !here && stage !== "closed" ? (
          <Text size="sm" c="dimmed">
            いま
            <Anchor component={Link} to={traceUrl(traceId)} inherit>
              ほかの記録
            </Anchor>
            の途中です。このゴールには入っていません。
          </Text>
        ) : null}
        <FailureAlert failure={startError ?? stopError} />
      </Stack>
    </Paper>
  );
}

/** 次に読むサブゴールを、読む画面で開くボタン。読む範囲のあるサブゴールが残っていなければ出さない。 */
function NextSubgoal({ edits, firstSteps }: { edits: GoalEdits; firstSteps: FirstSteps }) {
  const steps = nextToRead(edits.subgoals)?.steps;
  const step = steps ? firstSteps.of(steps) : undefined;
  if (!steps || step === undefined) {
    return null;
  }
  return (
    <Button component={Link} to={readUrl(steps.trace, step)} leftSection={<Glyph icon={actionIcons.openFile} />}>
      次のサブゴールを読む
    </Button>
  );
}

const titles: Readonly<Record<(typeof goalStages)[number], string>> = {
  record: "処理を記録する",
  read: "トレースをサブゴールに分けて読む",
  conclude: "結論を書いて、ゴールを閉じる",
};

/** 進み具合の手順。いましていることにだけ、することの説明を付ける。閉じたゴールでは、しなかったものを済みにしない。 */
function progressSteps(stage: GoalStage, goal: Goal, edits: GoalEdits, recording: boolean): GuideStep[] {
  const now = stage === "closed" ? -1 : goalStages.indexOf(stage);
  const done = stage === "closed" ? doneStages(goal, edits) : goalStages.slice(0, now);
  return [
    { title: "ゴールを立てる", state: "done" },
    ...goalStages.map((s, i): GuideStep => {
      const state = done.includes(s) ? "done" : i === now ? "now" : "later";
      return { title: titles[s], state, detail: state === "now" ? stageDetail(s, edits, recording) : undefined };
    }),
  ];
}

function stageDetail(stage: (typeof goalStages)[number], { subgoals }: GoalEdits, recording: boolean): string {
  switch (stage) {
    case "record":
      return recording
        ? "記録の途中です。調べたい操作が終わったら「記録を終える」を押します。"
        : "YAML を送ると、送ったあとの処理を記録し、トレースをこのゴールに入れます。kubectl で操作するときは、先に「記録を始める」を押します。記録済みのトレースは、下の「このゴールのトレース」から入れられます。";
    case "read":
      return subgoals.length === 0
        ? "下の「トレースから下書きする」で、サブゴールの下書きを作れます。「サブゴールを足す」で、自分でも足せます。"
        : `サブゴール ${subgoals.length} 件のうち ${doneCount(subgoals)} 件が済みました。読み終えたものにチェックを付けます。`;
    case "conclude":
      return "サブゴールがすべて済みました。分かったことを「結論」に書いて、「ゴールを閉じる」を押します。";
  }
}
