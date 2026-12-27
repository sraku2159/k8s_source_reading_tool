import { Anchor, Badge, Button, Group, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router";
import type { Goal } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { actionIcons, badgeIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { goalUrl, isValidTitle, subgoalProgress } from "./goal/goals";
import { useGoals } from "./goal/useGoals";
import { formatDateTime } from "../api/timestamp";
import { FailureAlert } from "../ui/FailureAlert";
import { UnreadableNotice } from "../ui/UnreadableNotice";

/**
 * ゴールの一覧（docs/decisions/0023-goal-driven-reading.md の1）。確かめたいことを書いてゴールを立てると、そのゴールの
 * ページを開く。一覧は書き換えた時刻の新しいものから並べ、押すとそのゴールを開く。
 */
export function GoalListPage() {
  const { list, create, actionError } = useGoals();
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        ゴール
      </Title>
      <NewGoal create={create} />
      <FailureAlert failure={actionError} />
      <GoalListView list={list} />
    </Stack>
  );
}

/** ゴールを立てるフォーム。作れたら、そのゴールのページに移る。 */
function NewGoal({ create }: { create: (title: string) => Promise<string | undefined> }) {
  const [title, setTitle] = useState("");
  const [creating, setCreating] = useState(false);
  const navigate = useNavigate();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setCreating(true);
    void create(title).then((id) => {
      setCreating(false);
      if (id) {
        void navigate(goalUrl(id), { viewTransition: true });
      }
    });
  };
  return (
    <form onSubmit={submit} aria-label="ゴールを立てる">
      <Group align="flex-end">
        <TextInput
          label="確かめたいこと"
          placeholder="例: Deployment の replicas を変えると、だれが Pod を増やすか"
          value={title}
          onChange={(e) => setTitle(e.currentTarget.value)}
          style={{ flex: "1 1 24em" }}
        />
        <Button
          leftSection={<Glyph icon={actionIcons.newGoal} />}
          type="submit"
          disabled={!isValidTitle(title) || creating}
        >
          ゴールを立てる
        </Button>
      </Group>
    </form>
  );
}

function GoalListView({ list }: { list: ReturnType<typeof useGoals>["list"] }) {
  switch (list.state) {
    case "loading":
      return <Loading>ゴールを取得中</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return (
        <>
          <UnreadableNotice items={list.unreadable} />
          <ReadableGoals goals={list.goals} allRead={list.unreadable.length === 0} />
        </>
      );
  }
}

/** 読めたゴールの一覧。allRead は、読めないゴールがないこと（1つも読めなかっただけなら「まだありません」とは出さない）。 */
function ReadableGoals({ goals, allRead }: { goals: readonly Goal[]; allRead: boolean }) {
  if (goals.length === 0) {
    return allRead ? (
      <EmptyState>ゴールはまだありません。確かめたいことを書いて、ゴールを立ててください。</EmptyState>
    ) : null;
  }
  return (
    <Paper withBorder radius="sm">
      <ol aria-label="ゴール" style={{ listStyle: "none", margin: 0, padding: 0 }}>
        {goals.map((g, i) => (
          <GoalItem key={g.id} goal={g} first={i === 0} />
        ))}
      </ol>
    </Paper>
  );
}

function GoalItem({ goal, first }: { goal: Goal; first: boolean }) {
  const progress = subgoalProgress(goal);
  return (
    <Group
      component="li"
      aria-label={goal.title}
      wrap="nowrap"
      gap="sm"
      px="sm"
      py={6}
      style={first ? undefined : { borderTop: "1px solid var(--mantine-color-default-border)" }}
    >
      <Stack gap={0} style={{ flex: 1, minWidth: 0 }}>
        <Text size="sm" style={{ overflowWrap: "anywhere" }}>
          <Anchor component={Link} to={goalUrl(goal.id)} viewTransition inherit fw={500}>
            {goal.title}
          </Anchor>
        </Text>
        <Text size="xs" c="dimmed">
          <time>{formatDateTime(goal.updatedAt)}</time> に更新
          {progress ? ` ・ ${progress}` : null}
        </Text>
      </Stack>
      {goal.closed ? (
        <Badge leftSection={<Glyph icon={badgeIcons.done} size="small" />} variant="light">
          閉じた
        </Badge>
      ) : null}
    </Group>
  );
}
