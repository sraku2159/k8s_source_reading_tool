import { Alert, Anchor, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import type { ReactNode } from "react";
import { Link, useParams } from "react-router";
import type { Capture } from "../gen/ui/v1/ui_pb";
import { captureListUrl, missingCaptureNote, recordUnreadable, unreadableRecordNote } from "./capture/captures";
import { Loading } from "../ui/Loading";
import { useCaptureDumpReader, useCaptures } from "./capture/useCaptures";
import { DumpGoroutines } from "./dump/DumpGoroutines";
import { formatDuration } from "../api/duration";
import { shortFunction } from "../api/functionName";
import { formatDateTime } from "../api/timestamp";
import { FailureAlert } from "../ui/FailureAlert";

/**
 * 詳しく記録する関数の入口で取ったスナップショットの中を見るページ。取った瞬間の goroutine を並べ、その関数を呼んだ
 * goroutine は先頭に出し、そのスタックを右のパネルに出しておく。スナップショットはコンポーネントのコンテナのエージェントが開く。
 */
export function CaptureDumpPage() {
  const { captureId = "" } = useParams();
  const { list } = useCaptures();
  const header = (
    <>
      <Title order={1} size="h2">
        関数の入口で取ったスナップショット {captureId}
      </Title>
      <Group>
        <Anchor component={Link} to={captureListUrl(captureId)} size="sm">
          スナップショットの一覧に戻る
        </Anchor>
      </Group>
    </>
  );
  if (list.state !== "loaded") {
    return (
      <Stack component="section" gap="md">
        {header}
        {list.state === "loading" ? <Loading>スナップショットの情報を取得中</Loading> : null}
        {list.state === "failed" ? <FailureAlert failure={list.failure} /> : null}
      </Stack>
    );
  }
  return <CaptureView captureId={captureId} capture={list.captures.find((c) => c.id === captureId)} header={header} />;
}

function CaptureView({
  captureId,
  capture,
  header,
}: {
  captureId: string;
  capture: Capture | undefined;
  header: ReactNode;
}) {
  const reader = useCaptureDumpReader(captureId, capture?.component ?? "");
  if (!capture) {
    return (
      <Stack component="section" gap="md">
        {header}
        <Alert color="danger">スナップショット {captureId} は一覧にありません。すでに消えているかもしれません。</Alert>
      </Stack>
    );
  }
  const taken = (
    <>
      {header}
      <Paper withBorder p="sm" radius="sm" aria-label="スナップショットを取ったところ">
        <Text size="sm">
          {recordUnreadable(capture) ? (
            <>
              <time>{formatDateTime(capture.at)}</time> に取った {capture.component} のスナップショットです。
              {unreadableRecordNote}
            </>
          ) : (
            <>
              goroutine {capture.goroutine.toString()} が <time>{formatDateTime(capture.at)}</time> に{" "}
              {capture.component} の{" "}
              <Code fw={600} title={capture.function}>
                {shortFunction(capture.function)}
              </Code>{" "}
              を呼んだときに取りました。止めた時間は {formatDuration(capture.paused)}です。
            </>
          )}
        </Text>
      </Paper>
    </>
  );
  if (capture.missing) {
    return (
      <Stack component="section" gap="md">
        {taken}
        <Alert color="warning">{missingCaptureNote}</Alert>
      </Stack>
    );
  }
  return (
    <DumpGoroutines
      key={reader.key}
      reader={reader}
      entry={recordUnreadable(capture) ? undefined : capture.goroutine}
      header={
        <>
          {taken}
          <Text size="sm" c="dimmed">
            スナップショットを取った瞬間の goroutine
            です。1つ選ぶと、そのスタックと引数・ローカル変数を右のパネルに出します。
          </Text>
        </>
      }
    />
  );
}
