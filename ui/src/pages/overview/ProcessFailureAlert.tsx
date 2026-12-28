import { Alert, Anchor, Code, Stack, Text } from "@mantine/core";
import { Link } from "react-router";
import { formatDateTime } from "../../api/timestamp";
import type { LaunchArgs, LogLine, ProcessFailure } from "../../gen/ui/v1/ui_pb";
import { componentPagePath } from "../component/componentPageLinks";
import { describeLogError, formatLogTime, linesSince, type LogsState } from "../component/logLines";
import { useLogs } from "../component/useLogs";
import { causeLines } from "./causeLines";
import { ChangedOptionsNote } from "./ChangedOptionsNote";
import { describeFailure, describeKind, failureKind } from "./processFailure";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { optionErrors } from "./refusedOptions";
import { describeFailureReason } from "./failureReason";
import { FailureText } from "../../ui/FailureAlert";

/** 失敗と一緒に出す、最後のログの行の数と、原因と見られる行の数。 */
const lastLines = 8;
const maxCauses = 3;

/**
 * コンポーネント name のプロセスの失敗。終了コード、失敗の種類、理由、設定のページで変えた起動オプション、原因と見られる行、最後の
 * ログの数行と、実行のログのページへのリンクを出す。launchArgs は、最後の起動での起動オプションの渡し方と変えた設定値（失敗の種類を
 * 分けるのに使う）。ログを読み続けるので、使う側は name ごとに key を変える（useLogs）。
 */
export function ProcessFailureAlert({
  name,
  failure,
  launchArgs,
}: {
  name: string;
  failure: ProcessFailure;
  launchArgs?: LaunchArgs;
}) {
  const { heading, detail } = describeFailure(failure);
  const reason = describeFailureReason(failure);
  // 実行のログは起動し直しても続くので、前のプロセスの行を除く。
  const all = useLogs(name, "run");
  const logs = { ...all, lines: linesSince(all.lines, failure.startedAt) };
  const errors = optionErrors(launchArgs?.settings, logs.lines);
  const refused = errors.some((e) => e.relation === "refused");
  const kind = describeKind(name, failureKind(failure, launchArgs, refused));
  return (
    <Alert color="danger" title={heading}>
      <Stack gap="xs">
        <Text size="sm">{detail}</Text>
        {failure.retryAt ? (
          <Text size="sm" aria-label="起動し直しの予定">
            このツールが、リーダーを失って終わった {name} の起動し直しに失敗しました。
            {formatDateTime(failure.retryAt)} に、自動でもう一度起動します。待っているあいだに、ほかの操作もできます。
          </Text>
        ) : null}
        <Text size="sm" aria-label="失敗の種類">
          <strong>{kind.label}。</strong>
          {kind.note}
        </Text>
        {reason ? (
          <div>
            <Text size="sm">理由: {reason.text}</Text>
            <ErrorDetail text={reason.detail} />
          </div>
        ) : null}
        <ChangedOptionsNote
          name={name}
          settings={launchArgs?.settings}
          errors={errors}
          exited={failure.exitCode !== undefined}
          reading={logs.error ? "failed" : logs.opened ? "read" : "loading"}
        />
        <FailureLog name={name} logs={logs} />
        <Anchor component={Link} to={componentPagePath(name, "logs")} size="sm">
          実行のログを見る
        </Anchor>
      </Stack>
    </Alert>
  );
}

/**
 * name の実行のログ logs の、原因と見られる行と、最後の lastLines 行。出しているあいだに届いた行で更新する。エラーのあとに起動オプションの
 * 一覧（数百行）を出して終わるコンポーネントでは、最後の行に原因が残らないので、分けて出す。
 */
function FailureLog({ name, logs }: { name: string; logs: LogsState }) {
  const shown = logs.lines.slice(-lastLines);
  const causes = causeLines(logs.lines, { tail: lastLines, max: maxCauses });
  return (
    <>
      {causes.length > 0 ? (
        <Stack component="section" gap={4} aria-label="原因と見られる行">
          <Text size="sm" fw={600}>
            原因と見られる行
          </Text>
          <Text size="sm">
            最後のログより前に、エラーメッセージと見られる行がありました。書式だけで選んでいるので、本当の原因とは限りません。
          </Text>
          <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
            {causes.map(({ time, text }) => `${formatLogTime(time)} ${text}`).join("\n")}
          </Code>
        </Stack>
      ) : null}
      <LastLog name={name} logs={logs} shown={shown} />
    </>
  );
}

function LastLog({ name, logs, shown }: { name: string; logs: LogsState; shown: readonly LogLine[] }) {
  return (
    <Stack component="section" gap={4} aria-label="最後のログ">
      <Text size="sm" fw={600}>
        最後のログ（新しい {lastLines} 行まで）
      </Text>
      {logs.error ? (
        <Text component="div" size="sm">
          <FailureText failure={describeLogError(name, logs.error)} />
        </Text>
      ) : null}
      {shown.length > 0 ? (
        <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
          {shown.map((line) => line.text).join("\n")}
        </Code>
      ) : logs.error ? null : (
        <Text size="sm" c="dimmed">
          {logs.opened ? "このプロセスが書いたログはありません。" : "ログを取得中"}
        </Text>
      )}
    </Stack>
  );
}
