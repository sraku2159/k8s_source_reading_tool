import { Alert, Anchor, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Capture } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../component/Loading";
import { LabeledValue } from "../snapshot/LabeledValue";
import { formatBytes, formatPaused } from "../snapshot/snapshots";
import { RemoveButton } from "../snapshot/RemoveButton";
import { shortFunction } from "../trace/stepFlow";
import { formatDateTime } from "../trace/traceView";
import { captureAnchor, captureUrl } from "./captures";
import { useCaptures } from "./useCaptures";

/**
 * 詳しく記録する関数の入口で取ったスナップショット（docs/decisions/0019-detailed-functions.md の案G）の一覧。
 * スナップショットのページと、ゴールのページの横のパネルの「スナップショット」タブに出す。開くと goroutine とスタックと値を
 * 見られ、要らなくなったら消せる。goalId があれば、そのゴールに結んだトレースに付いたものだけを出す。
 */
export function CaptureList({ goalId = "" }: { goalId?: string }) {
  const { list, remove, removeError } = useCaptures(goalId);
  return (
    <Stack component="section" aria-labelledby="captures-heading" gap="sm">
      <Title order={2} size="h3" id="captures-heading">
        関数の入口で取ったスナップショット
      </Title>
      <Text size="sm" c="dimmed">
        詳しく記録する関数を指定して記録すると、その関数の入口に当たったときに、コンポーネントのスナップショットを取ります。取る回数は関数ごとに決めます。
        スナップショットを置く場所はコンポーネントごとに上限があり、上限に近づくと、記録を始める前に、ゴールに結んでいない古いものから消えます（消えるものは、送信のページで送る前に出します）。
        {goalId ? "ここには、このゴールのトレースを記録したときに取ったものだけを出します。" : null}
      </Text>
      {removeError ? (
        <Alert color="danger" aria-label="関数の入口で取ったスナップショットの削除の失敗">
          {removeError}
        </Alert>
      ) : null}
      <CaptureListView list={list} onRemove={remove} forGoal={goalId !== ""} />
    </Stack>
  );
}

function CaptureListView({
  list,
  onRemove,
  forGoal,
}: {
  list: ReturnType<typeof useCaptures>["list"];
  onRemove: (id: string) => void;
  forGoal: boolean;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>関数の入口で取ったスナップショットの一覧を取得中</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.captures.length === 0 && forGoal) {
        return <EmptyState>このゴールのトレースで取った、関数の入口のスナップショットはまだありません。</EmptyState>;
      }
      if (list.captures.length === 0) {
        return <EmptyState>関数の入口で取ったスナップショットはまだありません。</EmptyState>;
      }
      return (
        <Stack
          component="ol"
          aria-label="関数の入口で取ったスナップショット"
          gap="xs"
          m={0}
          p={0}
          style={{ listStyle: "none" }}
        >
          {list.captures.map((c) => (
            <CaptureItem key={c.id} capture={c} onRemove={() => onRemove(c.id)} />
          ))}
        </Stack>
      );
  }
}

function CaptureItem({ capture, onRemove }: { capture: Capture; onRemove: () => void }) {
  return (
    <Paper
      component="li"
      id={captureAnchor(capture.id)}
      aria-label={`関数の入口のスナップショット ${capture.id}`}
      withBorder
      p="sm"
      radius="sm"
    >
      <Stack gap={4}>
        <Group justify="space-between" gap="xs">
          <Group gap="sm">
            <Code fw={600}>{capture.id}</Code>
            <Text size="sm" c="dimmed">
              <time>{formatDateTime(capture.at)}</time>
            </Text>
          </Group>
          <Group gap="xs">
            <Anchor
              component={Link}
              to={captureUrl(capture.id)}
              size="sm"
              aria-label={`スナップショット ${capture.id} の goroutine を見る`}
            >
              goroutine を見る
            </Anchor>
            <RemoveButton
              confirm={`スナップショット ${capture.id} を ${capture.component} のコンテナから消します（トレースは残ります）。`}
              onRemove={onRemove}
            />
          </Group>
        </Group>
        <Text size="sm">
          {capture.component} の{" "}
          <Code title={capture.function} style={{ overflowWrap: "anywhere" }}>
            {shortFunction(capture.function)}
          </Code>
        </Text>
        <Group gap="lg">
          <LabeledValue label="goroutine">{capture.goroutine.toString()}</LabeledValue>
          <LabeledValue label="止めた時間">{formatPaused(capture.paused)}</LabeledValue>
          <LabeledValue label="ディスクの使用量">{formatBytes(capture.diskUsage)}</LabeledValue>
        </Group>
      </Stack>
    </Paper>
  );
}
