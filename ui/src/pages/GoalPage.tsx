import { Alert, Button, Checkbox, Fieldset, Group, Stack, Tabs, Text, TextInput, Textarea, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { Link, useParams } from "react-router";
import type { Goal } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { usePageCommands } from "../ui/PageCommands";
import { actionIcons } from "../ui/icons";
import { panelCommands } from "../ui/sidePanel";
import { SidePanelLayout } from "../ui/SidePanelLayout";
import { useSidePanel } from "../ui/useSidePanel";
import { BreakpointTools } from "./breakpoint/BreakpointTools";
import { Loading } from "../ui/Loading";
import {
  addSubgoal,
  canSave,
  editsOf,
  goalPanelLabels,
  goalSubmitUrl,
  goalPanels,
  hasChanges,
  isValidTitle,
  parseGoalPanel,
  removeSubgoal,
  updateSubgoal,
  type GoalEdits,
  type SubgoalEdit,
} from "./goal/goals";
import { GoalEditVersions } from "./goal/GoalEditVersions";
import { GoalTraces } from "./goal/GoalTraces";
import { SubgoalDraftTools } from "./goal/SubgoalDraftTools";
import { useFirstSteps } from "./goal/useFirstSteps";
import { ReadingPanel } from "./goal/ReadingPanel";
import { useCurrentGoal } from "./goal/CurrentGoal";
import { useGoal, type SaveState } from "./goal/useGoal";
import { readUrl } from "./read/readView";
import { SnapshotTools } from "./snapshot/SnapshotTools";
import { FailureAlert } from "../ui/FailureAlert";

/**
 * ゴールのページ（docs/decisions/0023-goal-driven-reading.md の1）。開いただけでは、ブレークポイントと観測する箇所を
 * 替えない。「このゴールで読む」を押すと、このゴールのものに替わる（ReadingPanel）。ゴールの文、送る YAML、
 * メモ、サブゴールを書き換えて保存できる。「このゴールの YAML を送る」から送ると、記録したトレースがこのゴールに入り、
 * ゴールのトレースの一覧に出る（0031 の「トレースをゴールに結ぶ」）。
 * 横のパネルにブレークポイントとスナップショットのタブを出し、データを送る前やトレースを開く前にも使えるようにする。
 */
export function GoalPage() {
  const { goalId = "" } = useParams();
  // ゴールを移ったら、前のゴールの保存の結果を持ち越さないよう、部品ごと作り直す。
  return <GoalView key={goalId} id={goalId} />;
}

function GoalView({ id }: { id: string }) {
  const { goal, save, run, reload } = useGoal(id);
  switch (goal.state) {
    case "loading":
      return <Loading>ゴールを取得中</Loading>;
    case "failed":
      return <FailureAlert failure={goal.failure} />;
    case "loaded":
      return (
        <SidePanelLayout
          id="goal"
          main={
            <Stack component="section" gap="md" pr="xs">
              <Title order={1} size="h2" style={{ overflowWrap: "anywhere" }}>
                {goal.goal.title}
              </Title>
              <Group>
                <Button
                  component={Link}
                  to={goalSubmitUrl(id)}
                  variant="default"
                  leftSection={<Glyph icon={actionIcons.send} />}
                >
                  このゴールの YAML を送る
                </Button>
              </Group>
              <ReadingPanel goal={goal.goal} />
              {/* 保存して読み直したら、書きかけのフォームを読み直したゴールで作り直す。 */}
              <GoalForm
                key={`${goal.goal.updatedAt?.seconds ?? 0n}.${goal.goal.updatedAt?.nanos ?? 0}`}
                goal={goal.goal}
                save={save}
                onSave={run}
                onReload={reload}
              />
              <GoalTraces traceIds={goal.goal.traces} />
              <GoalEditVersions traceIds={goal.goal.traces} />
            </Stack>
          }
          side={<GoalSideTabs goalId={id} />}
        />
      );
  }
}

/**
 * 横のパネルのタブ（ブレークポイント、スナップショット）。開いているタブは URL のクエリ（panel）に持つ。
 * ブレークポイントは、読んでいるゴールのものなので、このゴールを読んでいないときは、ここで置いても残らないと書く。スナップショットは、このゴールで取ったものだけを出し、
 * 取るとこのゴールに入る（docs/decisions/0031-goal-store.md の「スナップショットをゴールに結ぶ」）。
 */
function GoalSideTabs({ goalId }: { goalId: string }) {
  const [panel, select] = useSidePanel(parseGoalPanel);
  usePageCommands(
    panelCommands({ prefix: "goal", panels: goalPanels, labels: goalPanelLabels, current: panel, select }),
  );
  const { current } = useCurrentGoal();
  const elsewhere = current.state === "loaded" && current.goal?.id !== goalId;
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
        {elsewhere ? (
          <Text size="sm" mb="xs" role="note" aria-label="ブレークポイントを保存する所">
            このゴールを読んでいないので、ここで置くブレークポイントは
            {current.goal ? `「${current.goal.title}」に保存します。` : "どのゴールにも保存しません。"}
          </Text>
        ) : null}
        <BreakpointTools />
      </Tabs.Panel>
      <Tabs.Panel value="snapshots" pt="xs">
        <SnapshotTools goalId={goalId} />
      </Tabs.Panel>
    </Tabs>
  );
}

interface GoalFormProps {
  goal: Goal;
  save: SaveState;
  onSave: (edits: GoalEdits) => Promise<void>;
  onReload: () => Promise<void>;
}

/** ゴールの文、送る YAML、メモ、サブゴールの入力フォームと、保存のボタン。 */
function GoalForm({ goal, save, onSave, onReload }: GoalFormProps) {
  const [edits, setEdits] = useState<GoalEdits>(() => editsOf(goal));
  const set = (key: "title" | "object" | "note") => (e: { currentTarget: { value: string } }) => {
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
      {/* 保存のあとは読み直したゴールでフォームを作り直すので、保存中に打った文字が消えないようフォームを止める。 */}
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
          <SubgoalFields
            subgoals={edits.subgoals}
            onChange={(subgoals) => setEdits((prev) => ({ ...prev, subgoals }))}
          />
          <SubgoalDraftTools
            traceIds={goal.traces}
            subgoalCount={edits.subgoals.length}
            onApply={(subgoals) => setEdits((prev) => ({ ...prev, subgoals }))}
          />
          <Group>
            <Button
              leftSection={<Glyph icon={actionIcons.save} />}
              type="submit"
              disabled={!changed || !canSave(edits) || save.state === "saving"}
            >
              {save.state === "saving" ? "保存しています" : "保存する"}
            </Button>
            {save.state === "saved" && !changed ? (
              <Text size="sm" c="dimmed">
                保存しました
              </Text>
            ) : null}
          </Group>
          {save.state === "failed" ? <FailureAlert failure={save.failure} /> : null}
          {save.state === "conflict" ? <ConflictNotice onReload={onReload} /> : null}
        </Stack>
      </fieldset>
    </form>
  );
}

/**
 * サブゴールの入力フォーム（docs/decisions/0023-goal-driven-reading.md の 1）。足す、消す、文を書き換える、読み終えたら済みにする。
 * 変えた中身は、ほかの入力と一緒に「保存する」で残す。
 */
function SubgoalFields({
  subgoals,
  onChange,
}: {
  subgoals: readonly SubgoalEdit[];
  onChange: (subgoals: SubgoalEdit[]) => void;
}) {
  const firstSteps = useFirstSteps(subgoals.flatMap((s) => s.steps ?? []));
  return (
    <Fieldset legend="サブゴール" variant="unstyled">
      <Stack gap="xs">
        {subgoals.length === 0 ? (
          <EmptyState>サブゴールはまだありません。確かめたいことを小さく分けて、順に足せます。</EmptyState>
        ) : (
          <Stack component="ol" aria-label="サブゴール" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
            {subgoals.map((s, i) => {
              const name = `サブゴール ${i + 1}`;
              return (
                <Group component="li" key={i} gap="xs" wrap="nowrap" align="flex-start">
                  <Checkbox
                    mt={8}
                    aria-label={`${name} を済みにする`}
                    checked={s.done}
                    onChange={(e) => onChange(updateSubgoal(subgoals, i, { done: e.currentTarget.checked }))}
                  />
                  <TextInput
                    aria-label={name}
                    value={s.title}
                    onChange={(e) => onChange(updateSubgoal(subgoals, i, { title: e.currentTarget.value }))}
                    error={isValidTitle(s.title) ? undefined : "サブゴールの文を入れてください"}
                    style={{ flex: 1 }}
                    styles={s.done ? { input: { textDecoration: "line-through" } } : undefined}
                  />
                  {s.steps ? <ReadRangeButton name={name} trace={s.steps.trace} step={firstSteps.of(s.steps)} /> : null}
                  <Button
                    leftSection={<Glyph icon={actionIcons.remove} />}
                    color="danger"
                    variant="subtle"
                    aria-label={`${name} を消す`}
                    onClick={() => onChange(removeSubgoal(subgoals, i))}
                  >
                    消す
                  </Button>
                </Group>
              );
            })}
          </Stack>
        )}
        {firstSteps.fellBack ? (
          <Text size="sm" c="dimmed">
            範囲のトレースを読めないサブゴールがあります。その「読む」は、保存したときの始まりのステップを開きます。
          </Text>
        ) : null}
        <Group>
          <Button
            leftSection={<Glyph icon={actionIcons.add} />}
            variant="default"
            onClick={() => onChange(addSubgoal(subgoals))}
          >
            サブゴールを足す
          </Button>
        </Group>
      </Stack>
    </Fieldset>
  );
}

/** サブゴールの範囲を、読む画面で最初のステップ step から開くボタン。step がまだ決まらなければ、読み込み中と出して押せなくする。 */
function ReadRangeButton({ name, trace, step }: { name: string; trace: string; step: string | undefined }) {
  const icon = <Glyph icon={actionIcons.openFile} />;
  if (step === undefined) {
    return (
      <Button leftSection={icon} variant="subtle" disabled aria-label={`${name} の範囲のトレースを読み込み中`}>
        読み込み中
      </Button>
    );
  }
  return (
    <Button
      component={Link}
      to={readUrl(trace, step)}
      leftSection={icon}
      variant="subtle"
      aria-label={`${name} の範囲を読む画面で開く`}
    >
      読む
    </Button>
  );
}

/**
 * ほかのタブが先にこのゴールを保存したので、保存しなかったことの通知。読み直すと、書きかけの中身は捨てて、保存された
 * 中身でフォームを作り直す（書きかけをコピーできるよう、自動では読み直さない）。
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
