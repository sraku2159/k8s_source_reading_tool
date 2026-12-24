import {
  Alert,
  Button,
  Checkbox,
  Fieldset,
  Group,
  List,
  Stack,
  Tabs,
  Text,
  TextInput,
  Textarea,
  Title,
} from "@mantine/core";
import { useState, type FormEvent } from "react";
import { Link, useParams } from "react-router";
import type { Goal } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { ErrorDetail } from "../ui/ErrorDetail";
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
  describeFailure,
  describeUnsavedProbes,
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
import { useOpenGoal, type OpenedGoal, type SaveState } from "./goal/useOpenGoal";
import { ChangeNoteAlert } from "./probes/ChangeNoteAlert";
import { readUrl } from "./read/readView";
import { SnapshotTools } from "./snapshot/SnapshotTools";

/**
 * ゴールのページ（docs/decisions/0023-goal-driven-reading.md の1）。開くとそのゴールを今のゴールにし、置いた
 * ブレークポイントをゴールの場所に置き直す（docs/decisions/0031-goal-store.md の案B）。ゴールの文、送る YAML、
 * メモ、サブゴールを書き換えて保存できる。「このゴールの YAML を送る」から送ると、記録したトレースがこのゴールに入り、
 * ゴールのトレースの一覧に出る（0031 の「トレースをゴールに結ぶ」）。
 * 横のパネルにブレークポイントとスナップショットのタブを出し、データを送る前やトレースを開く前にも使えるようにする。
 */
export function GoalPage() {
  const { goalId = "" } = useParams();
  // ゴールを移ったら、前のゴールの保存の結果を持ち越さないよう、部品ごと作り直す。
  return <OpenGoalView key={goalId} id={goalId} />;
}

function OpenGoalView({ id }: { id: string }) {
  const { goal, save, run, reload, discardAndOpen } = useOpenGoal(id);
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
              <OpenNotice opened={goal} onDiscardAndOpen={discardAndOpen} />
              {/* 保存して読み直したら、書きかけの欄を読み直したゴールで作り直す。 */}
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

/**
 * 今のゴールにできなかったこと、置けなかったブレークポイント、記録の途中に反映できなかった観測する箇所の知らせ。
 * 開くと外れる観測する箇所の変更があって開かなかったときは、外れるものを並べ、外して開くボタンを出す
 * （docs/decisions/0031-goal-store.md の「観測する箇所をゴールごとに持つ形」。本人の決め: 消える前に出す）。
 */
function OpenNotice({ opened, onDiscardAndOpen }: { opened: OpenedGoal; onDiscardAndOpen: () => void }) {
  if (opened.unsaved) {
    return <UnsavedProbesNotice lines={describeUnsavedProbes(opened.unsaved)} onDiscardAndOpen={onDiscardAndOpen} />;
  }
  if (!opened.opened) {
    return (
      <Alert color="warning" aria-label="今のゴールにできませんでした">
        この起動のしかたではブレークポイントを使えないので、今のゴールにせずに開いています。
      </Alert>
    );
  }
  return (
    <>
      {opened.failures.length > 0 ? (
        <Alert color="warning" aria-label="置けなかったブレークポイント">
          <Text size="sm">次のブレークポイントは今置けませんでした。場所はゴールに残しています。</Text>
          <List size="sm">
            {opened.failures.map((f, i) => (
              <List.Item key={i}>
                {describeFailure(f)}
                <ErrorDetail text={f.message} />
              </List.Item>
            ))}
          </List>
        </Alert>
      ) : null}
      {opened.probeNote ? (
        <ChangeNoteAlert
          note={opened.probeNote}
          label="記録中のトレースに反映できなかった観測する箇所"
          lead="観測する箇所をこのゴールのものに替えましたが、記録の途中のトレースに反映できなかったものがあります。"
        />
      ) : null}
    </>
  );
}

/** 開くと外れる観測する箇所の変更 lines と、外して開くボタン。 */
function UnsavedProbesNotice({ lines, onDiscardAndOpen }: { lines: string[]; onDiscardAndOpen: () => void }) {
  return (
    <Alert color="warning" aria-label="このゴールを開くと外れる観測する箇所">
      <Stack gap="xs">
        <Text size="sm">
          ゴールを開いていないときの観測する箇所の変更は、どのゴールにも保存していません。このゴールを開くと、次の
          {lines.length}
          件の変更が外れます。
        </Text>
        <List size="sm">
          {lines.map((l) => (
            <List.Item key={l} style={{ overflowWrap: "anywhere" }}>
              {l}
            </List.Item>
          ))}
        </List>
        <Text size="sm">
          今はこのゴールを開かずに表示しています。ブレークポイントと観測する箇所は前のままで、このゴールのものに替わっていません。
        </Text>
        <Group>
          <Button variant="default" leftSection={<Glyph icon={actionIcons.detach} />} onClick={onDiscardAndOpen}>
            変更を外してこのゴールを開く
          </Button>
        </Group>
      </Stack>
    </Alert>
  );
}

interface GoalFormProps {
  goal: Goal;
  save: SaveState;
  onSave: (edits: GoalEdits) => Promise<void>;
  onReload: () => Promise<void>;
}

/** ゴールの文、送る YAML、メモ、サブゴールの欄と、保存のボタン。 */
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
          {save.state === "failed" ? <Alert color="danger">{save.message}</Alert> : null}
          {save.state === "conflict" ? <ConflictNotice onReload={onReload} /> : null}
        </Stack>
      </fieldset>
    </form>
  );
}

/**
 * サブゴールの欄（docs/decisions/0023-goal-driven-reading.md の 1）。足す、消す、文を書き換える、読み終えたら済みにする。
 * 変えた中身は、ほかの欄と一緒に「保存する」で残す。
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
