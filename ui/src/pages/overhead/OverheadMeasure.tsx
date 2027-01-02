import { Alert, Anchor, Box, Button, Group, Loader, Paper, Stack, Text, TextInput, Title } from "@mantine/core";
import { useState, type FormEvent, type ReactNode } from "react";
import { Link } from "react-router";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { traceUrl } from "../trace/traceList";
import { maxRuns, parseRuns, type MeasurementStatus } from "./overhead";
import { useInitialRuns } from "./useInitialRuns";
import type { useOverheadMeasurement } from "./useOverheadMeasurement";
import { FailureAlert, FailureText } from "../../ui/FailureAlert";
import { unexplainedNotice } from "../../api/failure";

/**
 * 追跡のオーバーヘッドを測る（docs/requirements.md の手順2、#396）。送信と同じマニフェストを、追跡しないで runs 回、
 * 追跡して runs 回送り、変化が落ち着くまでの時間の差を測る。結果は記録したトレースに入るので、終わったら
 * そのトレースへのリンクを出す。記録の途中（busy）は測れないので、ボタンを押せなくする。
 */
export function OverheadMeasure({
  manifest,
  busy,
  measurement,
}: {
  manifest: string;
  busy: boolean;
  measurement: ReturnType<typeof useOverheadMeasurement>;
}) {
  const initialRuns = useInitialRuns();
  // 打つまでは undefined。設定を読み終えたら、初めの値が入る。
  const [typed, setTyped] = useState<string>();
  const runsText = typed ?? String(initialRuns);
  const runs = parseRuns(runsText);
  const { status, starting, startError, start, refresh } = measurement;
  const running = status.state === "running";
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (runs !== undefined) {
      start(manifest, runs);
    }
  };
  return (
    <Paper withBorder p="sm" radius="sm">
      <form aria-label="追跡のオーバーヘッドを測る" onSubmit={onSubmit}>
        <Stack gap="sm">
          <Title order={2} size="h3">
            追跡のオーバーヘッドを測る
          </Title>
          <Text size="sm" c="dimmed">
            エディタのマニフェストを、追跡しないときと追跡するときに同じ回数ずつ送ります。送ってから watch
            で新しい変化が来なくなるまでの時間を測り、2つの時間の差を出します。追跡するときの1回目だけをトレースに残し、ほかに作ったオブジェクトは消します。
          </Text>
          <TextInput
            label={`それぞれ送る回数（1〜${maxRuns}）`}
            description="はじめに入っている回数は、「ツールの設定」で変えられます"
            size="xs"
            type="number"
            min={1}
            max={maxRuns}
            value={runsText}
            onChange={(e) => setTyped(e.currentTarget.value)}
            aria-invalid={runs === undefined}
            error={
              runs === undefined ? (
                <span role="alert">送る回数は 1〜{maxRuns} の整数で入れてください。</span>
              ) : undefined
            }
            // ボタンを入力の右に並べ、ラベルとエラーは入力の上と下に出す。
            inputContainer={(input) => (
              <Group gap="xs" wrap="nowrap">
                <Box w={120}>{input}</Box>
                <Button
                  leftSection={<Glyph icon={actionIcons.measure} />}
                  type="submit"
                  disabled={busy || running || starting || runs === undefined || manifest.trim() === ""}
                >
                  測る
                </Button>
              </Group>
            )}
          />
          <FailureAlert failure={startError} />
          <MeasurementView status={status} refresh={refresh} />
        </Stack>
      </form>
    </Paper>
  );
}

/** 測定の状態の文と、そのあとに並べるリンクやボタン。 */
function StatusLine({
  alert = false,
  children,
  actions,
}: {
  alert?: boolean;
  children: ReactNode;
  actions?: ReactNode;
}) {
  const content = (
    <Group gap="sm">
      <Text component="div" size="sm" style={{ flex: "1 1 20em" }}>
        {children}
      </Text>
      {actions}
    </Group>
  );
  return alert ? (
    <Alert color="danger" aria-label="オーバーヘッドの測定の状態">
      {content}
    </Alert>
  ) : (
    <Paper aria-label="オーバーヘッドの測定の状態" p="xs" radius="sm" bg="var(--mantine-color-neutral-light)">
      {content}
    </Paper>
  );
}

function TraceLink({ traceId, children }: { traceId: string; children: ReactNode }) {
  return (
    <Anchor component={Link} to={traceUrl(traceId)} size="sm">
      {children}
    </Anchor>
  );
}

function MeasurementView({ status, refresh }: { status: MeasurementStatus; refresh: () => void }) {
  switch (status.state) {
    case "unknown":
      return status.failure ? (
        <StatusLine
          alert
          actions={
            <Button leftSection={<Glyph icon={actionIcons.reload} />} variant="default" onClick={refresh}>
              読み直す
            </Button>
          }
        >
          <FailureText failure={status.failure} />
        </StatusLine>
      ) : null;
    case "idle":
      return null;
    case "running":
      return (
        <StatusLine actions={<Loader size="sm" />}>
          {status.name} を {status.runs} 回ずつ送って測っています。終わるまで、送信と測定はできません。
        </StatusLine>
      );
    case "succeeded":
      return (
        <StatusLine actions={<TraceLink traceId={status.traceId}>結果のトレース {status.traceId}</TraceLink>}>
          {status.name} を {status.runs} 回ずつ送って測り終えました。
        </StatusLine>
      );
    case "failed":
      return (
        <StatusLine
          alert
          actions={
            status.traceId ? <TraceLink traceId={status.traceId}>記録したトレース {status.traceId}</TraceLink> : null
          }
        >
          <FailureText
            failure={unexplainedNotice(`${status.name} のオーバーヘッドの測定に失敗しました`, status.error)}
          />
        </StatusLine>
      );
  }
}
