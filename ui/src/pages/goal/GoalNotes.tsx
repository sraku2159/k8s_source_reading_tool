import { Anchor, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Goal } from "../../gen/ui/v1/ui_pb";
import { FailureAlert } from "../../ui/FailureAlert";
import { Loading } from "../../ui/Loading";
import { UnreadableNotice } from "../../ui/UnreadableNotice";
import { LinkedNotes } from "../notes/LinkedNotes";
import { goalLink, subgoalLink } from "../notes/notes";
import { useNotes } from "../notes/useNotes";

/**
 * ゴールのページのメモ（docs/decisions/0043-notes.md）。ゴールに付いているメモと、サブゴールごとに付いているメモを出し、どちらにも
 * 書ける。下書きしたサブゴールには、その範囲の処理の説明（note）も出す。ゴールのフォームとは別に、メモごとに保存する。
 */
export function GoalNotes({ goal }: { goal: Goal }) {
  const { list, actions } = useNotes();
  return (
    <Stack component="section" aria-labelledby="goal-notes-heading" gap="sm">
      <Title order={2} size="h4" id="goal-notes-heading">
        メモ
      </Title>
      <Text size="sm" c="dimmed">
        メモは1件ずつ保存します。ゴールを消しても残り、
        <Anchor component={Link} to="/notes" inherit>
          メモの一覧
        </Anchor>
        で探せます。
      </Text>
      <NotesOf goal={goal} list={list} actions={actions} />
    </Stack>
  );
}

function NotesOf({ goal, list, actions }: { goal: Goal } & ReturnType<typeof useNotes>) {
  switch (list.state) {
    case "loading":
      return <Loading>メモを取得中</Loading>;
    case "failed":
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      return (
        <>
          <FailureAlert failure={list.stale} />
          <UnreadableNotice items={list.unreadable} />
          <LinkedNotes
            link={goalLink(goal.id)}
            name="このゴール"
            notes={list.notes}
            goals={undefined}
            actions={actions}
          />
          {goal.subgoals.map((s, i) => (
            <Stack key={s.id || i} gap="xs">
              <Title order={3} size="h5" style={{ overflowWrap: "anywhere" }}>
                サブゴール {i + 1}: {s.title}
              </Title>
              {s.note !== "" ? (
                <Text size="sm" style={{ overflowWrap: "anywhere" }}>
                  {s.note}
                </Text>
              ) : null}
              {s.id === "" ? (
                <Text size="sm" c="dimmed">
                  ゴールをもう一度保存すると、このサブゴールにメモを書けます。
                </Text>
              ) : (
                <LinkedNotes
                  link={subgoalLink(goal.id, s.id)}
                  name={`サブゴール ${i + 1} `}
                  notes={list.notes}
                  goals={undefined}
                  actions={actions}
                />
              )}
            </Stack>
          ))}
        </>
      );
  }
}
