import { Anchor, Badge, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Goal } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { badgeIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { GoalStart } from "./goal/GoalStart";
import { goalUrl, subgoalProgress } from "./goal/goals";
import { useGoals } from "./goal/useGoals";
import { formatDateTime } from "../api/timestamp";
import { FailureAlert } from "../ui/FailureAlert";
import { UnreadableNotice } from "../ui/UnreadableNotice";

/**
 * ゴールの一覧（docs/decisions/0023-goal-driven-reading.md の1）。上に、ゴールの始め方を2つ出す（GoalStart）。知りたいことを書いてゴールを立てると、そのゴールの
 * ページを開く。一覧は書き換えた時刻の新しいものから並べ、押すとそのゴールを開く。
 */
export function GoalListPage() {
  const { list, create, actionError } = useGoals();
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        ゴール
      </Title>
      <GoalStart
        create={create}
        failure={actionError}
        goals={list.state === "loaded" && list.unreadable.length === 0 ? list.goals : undefined}
      />
      <GoalListView list={list} />
    </Stack>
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
      <EmptyState>ゴールはまだありません。知りたいことを書いて、ゴールを立ててください。</EmptyState>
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
