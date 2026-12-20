import { Alert, Button, Group, List, Stack, Tabs, Text, TextInput, Textarea, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { useParams } from "react-router";
import type { Goal } from "../gen/ui/v1/ui_pb";
import { Glyph } from "../ui/Glyph";
import { usePageCommands } from "../ui/PageCommands";
import { actionIcons } from "../ui/icons";
import { panelCommands } from "../ui/sidePanel";
import { SidePanelLayout } from "../ui/SidePanelLayout";
import { useSidePanel } from "../ui/useSidePanel";
import { BreakpointTools } from "./breakpoint/BreakpointTools";
import { Loading } from "./component/Loading";
import {
  describeFailure,
  goalPanelLabels,
  goalPanels,
  hasChanges,
  isValidTitle,
  parseGoalPanel,
  type GoalEdits,
} from "./goal/goals";
import { useOpenGoal, type OpenedGoal, type SaveState } from "./goal/useOpenGoal";
import { SnapshotTools } from "./snapshot/SnapshotTools";

/**
 * ゴールのページ（docs/decisions/0023-goal-driven-reading.md の1）。開くとそのゴールを今のゴールにし、置いた
 * ブレークポイントをゴールの場所に置き直す（docs/decisions/0031-goal-store.md の案B）。ゴールの文、送る YAML、
 * メモを書き換えて保存できる。
 * 横のパネルにブレークポイントとスナップショットのタブを出し、データを送る前やトレースを開く前にも使えるようにする。
 */
export function GoalPage() {
  const { goalId = "" } = useParams();
  // ゴールを移ったら、前のゴールの保存の結果を持ち越さないよう、部品ごと作り直す。
  return <OpenGoalView key={goalId} id={goalId} />;
}

function OpenGoalView({ id }: { id: string }) {
  const { goal, save, run, reload } = useOpenGoal(id);
  switch (goal.state) {
    case "loading":
      return <Loading>ゴールを開いています</Loading>;
    case "failed":
      return <Alert color="danger">{goal.message}</Alert>;
    case "loaded":
      return (
        <SidePanelLayout
          id="goal"
          main={
            <Stack component="section" gap="md" pr="xs">
              <Title order={1} size="h2" style={{ overflowWrap: "anywhere" }}>
                {goal.goal.title}
              </Title>
              <OpenNotice opened={goal} />
              {/* 保存して読み直したら、書きかけの欄を読み直したゴールで作り直す。 */}
              <GoalForm
                key={`${goal.goal.updatedAt?.seconds ?? 0n}.${goal.goal.updatedAt?.nanos ?? 0}`}
                goal={goal.goal}
                save={save}
                onSave={run}
                onReload={reload}
              />
            </Stack>
          }
          side={<GoalSideTabs goalId={id} />}
        />
      );
  }
}

/**
 * 横のパネルのタブ（ブレークポイント、スナップショット）。開いているタブは URL のクエリ（panel）に持つ。
 * ブレークポイントは今のゴールのものになる（OpenGoal が置き直す）。スナップショットは、このゴールで取ったものだけを出し、
 * 取るとこのゴールに入る（docs/decisions/0031-goal-store.md の「スナップショットをゴールに結ぶ」）。
 */
function GoalSideTabs({ goalId }: { goalId: string }) {
  const [panel, select] = useSidePanel(parseGoalPanel);
  usePageCommands(
    panelCommands({ prefix: "goal", panels: goalPanels, labels: goalPanelLabels, current: panel, select }),
  );
  return (
    <Tabs value={panel} onChange={select} keepMounted={false} pl="xs">
      <Tabs.List aria-label="横のパネル">
        {goalPanels.map((p) => (
          <Tabs.Tab key={p} value={p}>
            {goalPanelLabels[p]}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      <Tabs.Panel value="breakpoints" pt="xs">
        <BreakpointTools />
      </Tabs.Panel>
      <Tabs.Panel value="snapshots" pt="xs">
        <SnapshotTools goalId={goalId} />
      </Tabs.Panel>
    </Tabs>
  );
}

/** 今のゴールにできなかったことと、置けなかったブレークポイントの知らせ。 */
function OpenNotice({ opened }: { opened: OpenedGoal }) {
  if (!opened.opened) {
    return (
      <Alert color="warning" aria-label="今のゴールにできませんでした">
        この起動のしかたではブレークポイントを使えないので、今のゴールにせずに開いています。
      </Alert>
    );
  }
  if (opened.failures.length === 0) {
    return null;
  }
  return (
    <Alert color="warning" aria-label="置けなかったブレークポイント">
      <Text size="sm">次のブレークポイントは今置けませんでした。場所はゴールに残しています。</Text>
      <List size="sm">
        {opened.failures.map((f, i) => (
          <List.Item key={i}>{describeFailure(f)}</List.Item>
        ))}
      </List>
    </Alert>
  );
}

interface GoalFormProps {
  goal: Goal;
  save: SaveState;
  onSave: (edits: GoalEdits) => Promise<void>;
  onReload: () => Promise<void>;
}

/** ゴールの文、送る YAML、メモの欄と、保存のボタン。 */
function GoalForm({ goal, save, onSave, onReload }: GoalFormProps) {
  const [edits, setEdits] = useState<GoalEdits>({ title: goal.title, object: goal.object, note: goal.note });
  const set = (key: keyof GoalEdits) => (e: { currentTarget: { value: string } }) => {
    const value = e.currentTarget.value;
    setEdits((prev) => ({ ...prev, [key]: value }));
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    void onSave(edits);
  };
  const changed = hasChanges(goal, edits);
  return (
    <form onSubmit={submit} aria-label="ゴールの中身">
      {/* 保存のあとは読み直したゴールで欄を作り直すので、保存中に打った文字が消えないよう欄を止める。 */}
      <fieldset disabled={save.state === "saving"} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>
        <Stack gap="sm">
          <TextInput
            label="ゴールの文"
            value={edits.title}
            onChange={set("title")}
            error={isValidTitle(edits.title) ? undefined : "ゴールの文を入れてください"}
          />
          <Textarea
            label="送る YAML"
            description="データの送信で送るオブジェクト。空でもかまいません。"
            value={edits.object}
            onChange={set("object")}
            autosize
            minRows={3}
            styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
          />
          <Textarea
            label="メモ"
            description="Markdown で書けます。"
            value={edits.note}
            onChange={set("note")}
            autosize
            minRows={3}
          />
          <Group>
            <Button
              leftSection={<Glyph icon={actionIcons.save} />}
              type="submit"
              disabled={!changed || !isValidTitle(edits.title) || save.state === "saving"}
            >
              {save.state === "saving" ? "保存しています" : "保存する"}
            </Button>
            {save.state === "saved" && !changed ? (
              <Text size="sm" c="dimmed">
                保存しました
              </Text>
            ) : null}
          </Group>
          {save.state === "failed" ? <Alert color="danger">{save.message}</Alert> : null}
          {save.state === "conflict" ? <ConflictNotice onReload={onReload} /> : null}
        </Stack>
      </fieldset>
    </form>
  );
}

/**
 * ほかのタブが先にこのゴールを保存したので、保存しなかったことの知らせ。読み直すと、書きかけの中身は捨てて、保存された
 * 中身で欄を作り直す（書きかけを写せるよう、自動では読み直さない）。
 */
function ConflictNotice({ onReload }: { onReload: () => Promise<void> }) {
  return (
    <Alert color="warning" aria-label="ほかのタブで保存されています">
      <Stack gap="xs">
        <Text size="sm">
          このタブで読み込んだあとに、ほかのタブでこのゴールが保存されたので、保存していません。読み直すと、ここで書いた内容は消えます。残したい文はコピーしてから読み直してください。
        </Text>
        <Group>
          <Button
            leftSection={<Glyph icon={actionIcons.reload} size="small" />}
            variant="default"
            size="xs"
            onClick={() => void onReload()}
          >
            読み直す
          </Button>
        </Group>
      </Stack>
    </Alert>
  );
}
