import { Alert, Anchor, Button, Group, Text } from "@mantine/core";
import { Link } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { ChangeNoteAlert } from "../probes/ChangeNoteAlert";
import { useCurrentGoal } from "./CurrentGoal";
import { goalUrl, leaveEffect } from "./goals";
import { FailureText } from "../../ui/FailureAlert";

/** 画面の上に出す、読んでいるゴールと「やめる」。どのゴールも読んでいなければ何も出さない。 */
export function CurrentGoalBar() {
  const { current, busy, leave } = useCurrentGoal();
  if (current.state !== "loaded" || !current.goal) {
    return null;
  }
  const { id, title } = current.goal;
  return (
    <Group
      role="group"
      aria-label="読んでいるゴール"
      gap={6}
      wrap="nowrap"
      style={{ flex: "0 1 auto", maxWidth: "50%", minWidth: 0 }}
    >
      <Text component="div" size="xs" c="dimmed" truncate="end" style={{ minWidth: 0 }}>
        読んでいるゴール:{" "}
        <Anchor component={Link} to={goalUrl(id)} viewTransition inherit title={title}>
          {title}
        </Anchor>
      </Text>
      <Button
        size="compact-xs"
        variant="default"
        leftSection={<Glyph icon={actionIcons.detach} size="small" />}
        style={{ flex: "none" }}
        loading={busy}
        title={leaveEffect}
        onClick={() => void leave()}
      >
        やめる
      </Button>
    </Group>
  );
}

/** 読んでいるゴールをやめられなかったこと、観測する箇所を記録の途中のトレースに反映できなかったことの知らせ。 */
export function LeaveNoticeAlert() {
  const { leaveNotice } = useCurrentGoal();
  switch (leaveNotice?.state) {
    case undefined:
      return null;
    case "failed":
      return (
        <Alert color="danger" aria-label="ゴールをやめられませんでした" mb="md">
          <FailureText failure={leaveNotice.failure} />
        </Alert>
      );
    case "not-applied":
      return (
        <ChangeNoteAlert
          note={leaveNotice.note}
          label="記録中のトレースに反映できなかった観測する箇所"
          lead="ゴールをやめ、観測する箇所を組み込みのものに戻しましたが、記録の途中のトレースに反映できなかったものがあります。"
        />
      );
  }
}
