import { Anchor, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { Link } from "react-router";
import type { Capture } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Loading } from "../../ui/Loading";
import { LabeledValue } from "../../ui/LabeledValue";
import { formatBytes } from "../../api/bytes";
import { formatDuration } from "../../api/duration";
import { RemoveButton } from "../../ui/RemoveButton";
import { shortFunction } from "../../api/functionName";
import { formatDateTime } from "../../api/timestamp";
import {
  captureAnchor,
  captureListDescription,
  captureUrl,
  missingCaptureNote,
  recordUnreadable,
  unreadableRecordNote,
} from "./captures";
import { useCaptures } from "./useCaptures";
import { FailureAlert } from "../../ui/FailureAlert";
import { UnreadableNotice } from "../../ui/UnreadableNotice";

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
        {captureListDescription(goalId !== "")}
      </Text>
      <FailureAlert failure={removeError} label="関数の入口で取ったスナップショットの削除の失敗" />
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
      return <FailureAlert failure={list.failure} />;
    case "loaded":
      if (list.unreadable.length > 0) {
        return (
          <>
            <UnreadableNotice items={list.unreadable} />
            <CaptureItems captures={list.captures} onRemove={onRemove} />
          </>
        );
      }
      if (list.captures.length === 0 && forGoal) {
        return <EmptyState>このゴールのトレースで取った、関数の入口のスナップショットはまだありません。</EmptyState>;
      }
      if (list.captures.length === 0) {
        return <EmptyState>関数の入口で取ったスナップショットはまだありません。</EmptyState>;
      }
      return <CaptureItems captures={list.captures} onRemove={onRemove} />;
  }
}

function CaptureItems({ captures, onRemove }: { captures: readonly Capture[]; onRemove: (id: string) => void }) {
  return (
    <Stack
      component="ol"
      aria-label="関数の入口で取ったスナップショット"
      gap="xs"
      m={0}
      p={0}
      style={{ listStyle: "none" }}
    >
      {captures.map((c) => (
        <CaptureItem key={c.id} capture={c} onRemove={() => onRemove(c.id)} />
      ))}
    </Stack>
  );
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
            {capture.missing ? null : (
              <Anchor
                component={Link}
                to={captureUrl(capture.id)}
                size="sm"
                aria-label={`スナップショット ${capture.id} の goroutine を見る`}
              >
                goroutine を見る
              </Anchor>
            )}
            <RemoveButton
              confirm={`スナップショット ${capture.id} を ${capture.component} のコンテナから消します（トレースは残ります）。`}
              onRemove={onRemove}
            />
          </Group>
        </Group>
        <Text size="sm">
          {recordUnreadable(capture) ? (
            `${capture.component} のスナップショットです。${unreadableRecordNote}`
          ) : (
            <>
              {capture.component} の{" "}
              <Code title={capture.function} style={{ overflowWrap: "anywhere" }}>
                {shortFunction(capture.function)}
              </Code>
            </>
          )}
        </Text>
        <Group gap="lg">
          {recordUnreadable(capture) ? null : (
            <>
              <LabeledValue label="goroutine">{capture.goroutine.toString()}</LabeledValue>
              <LabeledValue label="止めた時間">{formatDuration(capture.paused)}</LabeledValue>
            </>
          )}
          <LabeledValue label="ディスクの使用量">{formatBytes(capture.diskUsage)}</LabeledValue>
          {capture.binaryDiskUsage > 0n ? (
            <LabeledValue label="一緒に残したバイナリ">
              {`${formatBytes(capture.binaryDiskUsage)}（同じビルドのスナップショットと共有）`}
            </LabeledValue>
          ) : null}
        </Group>
        {capture.missing ? (
          <Text size="sm" c="dimmed">
            {missingCaptureNote}
          </Text>
        ) : null}
      </Stack>
    </Paper>
  );
}
