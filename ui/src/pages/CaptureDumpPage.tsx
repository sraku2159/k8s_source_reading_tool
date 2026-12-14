import { Alert, Anchor, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { Link, useParams } from "react-router";
import type { Capture } from "../gen/ui/v1/ui_pb";
import { captureListUrl } from "./capture/captures";
import { Loading } from "./component/Loading";
import { useCaptureDumpReader, useCaptures } from "./capture/useCaptures";
import { DumpGoroutines } from "./dump/DumpGoroutines";
import { formatPaused } from "./snapshot/snapshots";
import { shortFunction } from "./trace/stepFlow";
import { formatDateTime } from "./trace/traceView";

/**
 * 詳しく記録する関数の入口で取ったスナップショットの中を見るページ。取った瞬間の goroutine を並べ、その関数を呼んだ
 * goroutine は先頭に出して開いておく。スナップショットはコンポーネントのコンテナのエージェントが開く。
 */
export function CaptureDumpPage() {
  const { captureId = "" } = useParams();
  const { list } = useCaptures();
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2">
        関数の入口で取ったスナップショット {captureId}
      </Title>
      <Stack gap={4}>
        <Text size="sm" c="dimmed">
          スナップショットを取った瞬間の goroutine です。開くと、そのスタックと引数・ローカル変数を出します。
        </Text>
        <Group>
          <Anchor component={Link} to={captureListUrl(captureId)} size="sm">
            スナップショットの一覧に戻る
          </Anchor>
        </Group>
      </Stack>
      {list.state === "loading" ? <Loading>スナップショットの情報を取得中</Loading> : null}
      {list.state === "failed" ? <Alert color="danger">{list.message}</Alert> : null}
      {list.state === "loaded" ? (
        <CaptureView captureId={captureId} capture={list.captures.find((c) => c.id === captureId)} />
      ) : null}
    </Stack>
  );
}

function CaptureView({ captureId, capture }: { captureId: string; capture: Capture | undefined }) {
  const reader = useCaptureDumpReader(captureId, capture?.component ?? "");
  if (!capture) {
    return (
      <Alert color="danger">スナップショット {captureId} は一覧にありません。すでに消えているかもしれません。</Alert>
    );
  }
  return (
    <>
      <Paper withBorder p="sm" radius="sm" aria-label="スナップショットを取ったところ">
        <Text size="sm">
          goroutine {capture.goroutine.toString()} が <time>{formatDateTime(capture.at)}</time> に {capture.component}{" "}
          の{" "}
          <Code fw={600} title={capture.function}>
            {shortFunction(capture.function)}
          </Code>{" "}
          を呼んだときに取りました。止めた時間は {formatPaused(capture.paused)}です。
        </Text>
      </Paper>
      <DumpGoroutines key={reader.key} reader={reader} entry={capture.goroutine} />
    </>
  );
}
