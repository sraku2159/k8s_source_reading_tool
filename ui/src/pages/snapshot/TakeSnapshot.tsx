import { Alert, Anchor, Button, Group, Paper, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { traceUrl } from "../trace/traceList";
import { formatDuration } from "../../api/duration";
import { snapshotsUrl } from "./snapshots";
import { useTakeSnapshot } from "./useTakeSnapshot";

/**
 * スナップショットを取るボタンと、その結果。取るあいだは、すべてのコンポーネントをまとめて短く止める。
 * 結果には止めた時間と、記録の途中ならマークを足したトレースへのリンクを出す。onDone は取り終えたあとに呼ぶ。
 * linkToList は、結果からスナップショットのページへのリンクを出すか（スナップショットのページの中では出さない）。
 * goalId があれば、取ったスナップショットをそのゴールに足す。
 */
export function TakeSnapshot({
  onDone,
  linkToList = false,
  goalId = "",
}: {
  onDone?: () => void;
  linkToList?: boolean;
  goalId?: string;
}) {
  const { take, run } = useTakeSnapshot(onDone, goalId);
  return (
    <Stack aria-label="スナップショットを取る" gap="xs">
      <Group>
        <Button
          leftSection={<Glyph icon={actionIcons.takeSnapshot} />}
          onClick={run}
          disabled={take.state === "taking"}
        >
          {take.state === "taking" ? "スナップショットを取っています" : "スナップショットを取る"}
        </Button>
      </Group>
      <TakeResult take={take} linkToList={linkToList} />
    </Stack>
  );
}

function TakeResult({ take, linkToList }: { take: ReturnType<typeof useTakeSnapshot>["take"]; linkToList: boolean }) {
  switch (take.state) {
    case "idle":
    case "taking":
      return null;
    case "failed":
      return (
        <Alert color="danger" aria-label="スナップショットの失敗">
          {take.message}
        </Alert>
      );
    case "taken":
      return (
        <Paper aria-label="スナップショットの結果" p="xs" radius="sm" bg="var(--mantine-color-success-light)">
          <Group gap="sm">
            <Text size="sm" style={{ flex: "1 1 20em" }}>
              スナップショット {take.snapshot.id} を取りました。止めた時間: {formatDuration(take.snapshot.paused)}。
              {take.traceId ? (
                <>
                  {" "}
                  記録中のトレース{" "}
                  <Anchor component={Link} to={traceUrl(take.traceId)} inherit>
                    {take.traceId}
                  </Anchor>{" "}
                  にスナップショットのマークを付けました。
                </>
              ) : null}
            </Text>
            {linkToList ? (
              <Anchor component={Link} to={snapshotsUrl(take.snapshot.id)} size="sm">
                スナップショットの一覧で見る
              </Anchor>
            ) : null}
          </Group>
        </Paper>
      );
  }
}
