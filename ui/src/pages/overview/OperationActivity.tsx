import { Alert, Anchor, Paper, Progress, Stack, Text } from "@mantine/core";
import { useLayoutEffect, useRef } from "react";
import { Link } from "react-router";
import { describePhase } from "../../cluster/commandPhase";
import { HistoryDownloads } from "../../cluster/HistoryDownloads";
import type { OperationLogState } from "../../cluster/useOperationLog";
import type { OperationLogLine, OperationStep } from "../../gen/ui/v1/ui_pb";
import { FailureText } from "../../ui/FailureAlert";
import { componentPagePath } from "../component/componentPageLinks";
import { formatLogTime } from "../component/logLines";
import { describeElapsed, describeLogLine, describeStall } from "./describeOperation";

/** スクロールの位置が一番下からこの幅（px）以内なら、一番下を表示しているとみなす。 */
const bottomSlackPx = 8;

/** 実行中の手順の経過時間、コマンドの進み具合、通信が止まっている可能性の警告、操作のログと、残りの履歴のダウンロード。 */
export function OperationActivity({ state: { log, failure } }: { state: OperationLogState }) {
  return (
    <Stack gap="xs">
      {log?.step ? <StepActivity step={log.step} /> : null}
      {failure ? (
        <Text component="div" size="sm">
          <FailureText failure={failure} />
        </Text>
      ) : null}
      {log && log.lines.length > 0 ? <OperationLog lines={log.lines} dropped={log.dropped} /> : null}
      {log && log.histories.length > 0 ? (
        <Stack component="section" gap={4} maw={640} aria-label="残りの変更履歴のダウンロード">
          <Text size="sm" fw={600}>
            残りの変更履歴のダウンロード
          </Text>
          <Text size="sm" c="dimmed">
            起動を早く始めるため、起動に使うバージョンのソースコードだけを先にダウンロードしました。リポジトリの残りの変更履歴は、バックグラウンドでダウンロードします。そのあいだもクラスタは使えます。ソースコードの行を変更した
            PR は、ダウンロードが終わると表示できます。
          </Text>
          <HistoryDownloads histories={log.histories} />
        </Stack>
      ) : null}
    </Stack>
  );
}

function StepActivity({ step }: { step: OperationStep }) {
  const { progress, output } = step;
  const phase = output ? describePhase(output) : undefined;
  const stall = describeStall(step);
  return (
    <Stack gap={4} maw={640} aria-label="実行中の手順" component="section">
      <Text size="sm">この手順の経過時間: {describeElapsed(step.elapsed)}</Text>
      {phase ? <Text size="sm">{phase}</Text> : null}
      {phase && output?.percent !== undefined ? <Progress value={output.percent} aria-label={phase} /> : null}
      {output ? (
        <Text size="xs" c="dimmed" ff="monospace" style={{ overflowWrap: "anywhere" }}>
          {output.text}
        </Text>
      ) : null}
      {phase && progress?.step === "resolve-source" ? (
        <Text size="sm" c="dimmed">
          初めて使うリポジトリでは、起動に使うバージョンのソースコードだけを先にダウンロードします。残りの変更履歴は、起動が終わってからバックグラウンドでダウンロードします。
        </Text>
      ) : null}
      {stall ? (
        <Alert color="warning" aria-label="通信の警告">
          {stall}
        </Alert>
      ) : null}
      {progress?.step === "build" ? (
        <Anchor component={Link} to={`${componentPagePath(progress.target, "logs")}?kind=build`} size="sm">
          ビルドのログを見る
        </Anchor>
      ) : null}
    </Stack>
  );
}

function OperationLog({ lines, dropped }: { lines: readonly OperationLogLine[]; dropped: number }) {
  const box = useRef<HTMLDivElement>(null);
  const atBottom = useRef(true);
  const last = dropped + lines.length;
  // 一番下を表示しているときだけ、行が増えたら一番下までスクロールする。上に戻って読んでいるときは動かさない。
  useLayoutEffect(() => {
    const el = box.current;
    if (el && atBottom.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, [last]);
  const onScroll = () => {
    const el = box.current;
    if (el) {
      atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight <= bottomSlackPx;
    }
  };
  return (
    <Stack component="section" gap={4} aria-label="操作のログ">
      <Text size="sm" fw={600}>
        操作のログ
      </Text>
      {dropped > 0 ? (
        <Text size="sm" c="dimmed">
          行数が上限を超えたので、古い {dropped} 行は消しました。
        </Text>
      ) : null}
      <Paper withBorder radius="sm" ref={box} onScroll={onScroll} style={{ maxHeight: 240, overflow: "auto" }}>
        <Text
          component="ol"
          aria-label="操作のログの行"
          ff="monospace"
          size="xs"
          m={0}
          p="xs"
          style={{ listStyle: "none", whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}
        >
          {lines.map((line, i) => (
            <li key={dropped + i} style={{ display: "flex", gap: "1ch" }}>
              <time style={{ flex: "none", color: "var(--mantine-color-dimmed)" }}>{formatLogTime(line.time)}</time>
              <span>{describeLogLine(line, lines[i - 1])}</span>
            </li>
          ))}
        </Text>
      </Paper>
    </Stack>
  );
}
