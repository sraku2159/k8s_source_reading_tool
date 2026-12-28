import { Alert, Anchor, Button, Code, Stack, Text } from "@mantine/core";
import { useState } from "react";
import { Link } from "react-router";
import { useApi } from "../../api/ApiProvider";
import { noticeOf, type FailureNotice } from "../../api/failure";
import { keepsRunning } from "../../cluster/componentState";
import { RunningOperationNote } from "../../cluster/RunningOperationNote";
import type { ComponentState } from "../../gen/ui/v1/ui_pb";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { componentPagePath } from "../component/componentPageLinks";
import { lastBuildSettings } from "../component/lastBuildSettings";
import { describeLogError } from "../component/logLines";
import { LeftOutOfRecordingNote } from "../component/LeftOutOfRecordingNote";
import { useLogs } from "../component/useLogs";
import { useRebuild } from "../component/useRebuild";
import { lastRun } from "./causeLines";
import { CompileErrorList } from "./CompileErrorList";
import { compileErrors } from "./compileErrors";
import { FailureText } from "../../ui/FailureAlert";

/** コンパイルエラーが見つからないときに出す、ビルドのログの最後の行の数。 */
const lastLines = 8;

/**
 * コンポーネント name のビルドの失敗。どのファイルのどの行がエラーかと、前のビルドのプロセスが動いているか、どう戻すかを出す。
 * ログを読み続けるので、使う側は name ごとに key を変える（useLogs）。
 */
export function BuildFailureAlert({ name, state }: { name: string; state: ComponentState }) {
  return (
    <Alert color="danger" aria-label="ビルドの失敗">
      <Stack gap="xs">
        <span>
          {isAbandonedBuild(state.buildError)
            ? "ビルドの途中で、このツールのバックエンドが起動し直したので、ビルドが終わりませんでした。ソースや設定値の誤りではないので、同じ内容でもう一度ビルドできます。"
            : "ビルドに失敗しました。"}
          {keepsRunning(state) ? "失敗したビルドは使わず、前のビルドのプロセスが動き続けています。" : null}
        </span>
        <BuildLogCause name={name} />
        <ErrorDetail text={state.buildError} />
        <Anchor component={Link} to={`${componentPagePath(name, "logs")}?kind=build`} size="sm">
          ビルドのログを見る
        </Anchor>
        {keepsRunning(state) ? <BackToLastBuild name={name} /> : null}
      </Stack>
    </Alert>
  );
}

/**
 * ビルドの失敗の理由 reason が、ビルドの途中でバックエンドがいなくなったことか（internal/adapter/componentruntime/agent の
 * errAbandonedBuild の文）。文が変わっていたら false にし、ふつうの失敗として元のエラーを見せる。
 */
export function isAbandonedBuild(reason: string): boolean {
  return reason.includes("the backend restarted before this build finished");
}

/**
 * 最後のビルドのログから、失敗の原因を出す。コンパイルエラーがあればそれだけを、なければログの最後の数行を出す（#971）。
 */
export function BuildLogCause({ name }: { name: string }) {
  const logs = useLogs(name, "build");
  const errors = compileErrors(logs.lines);
  const shown = lastRun(logs.lines).slice(-lastLines);
  return (
    <>
      {logs.error ? (
        <Text component="div" size="sm">
          <FailureText failure={describeLogError(name, logs.error)} />
        </Text>
      ) : null}
      {errors.length > 0 ? (
        <CompileErrorList errors={errors} />
      ) : shown.length > 0 ? (
        <Stack component="section" gap={4} aria-label="ビルドのログの最後の行">
          <Text size="sm" fw={600}>
            ビルドのログの最後の行（新しい {lastLines} 行まで）
          </Text>
          <Code block style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
            {shown.map((line) => line.text).join("\n")}
          </Code>
        </Stack>
      ) : logs.error ? null : (
        <Text size="sm" c="dimmed">
          {logs.opened ? "このビルドが書いたログはありません。" : "ログを取得中"}
        </Text>
      )}
    </>
  );
}

/** 動いているビルドと同じソースと設定値でビルドし直し、失敗の表示を消す操作と、その説明。 */
function BackToLastBuild({ name }: { name: string }) {
  const { cluster } = useApi();
  const { rebuild, sending, waiting, operation, error } = useRebuild(name);
  const [settingsError, setSettingsError] = useState<FailureNotice>();
  const back = () => {
    setSettingsError(undefined);
    lastBuildSettings(cluster, name).then(
      (settings) => rebuild(settings),
      (err: unknown) => setSettingsError(noticeOf("設定値の取得", err)),
    );
  };
  const failure = settingsError ?? error;
  return (
    <Stack gap={4} align="flex-start">
      <Text size="sm">
        もう一度ビルドしないときは、「前のビルドに戻す」を押します。いま動いているビルドと同じソースと設定値でビルドし直して、
        {name} を再起動します。読む画面で残した書き換えがあれば、消えずに残ります。
      </Text>
      <Button
        leftSection={<Glyph icon={actionIcons.undo} size="small" />}
        variant="default"
        size="xs"
        onClick={back}
        disabled={sending || waiting || operation !== ""}
      >
        前のビルドに戻す
      </Button>
      <RunningOperationNote operation={operation} blocked="前のビルドに戻せません" />
      <LeftOutOfRecordingNote />
      {failure ? (
        <Text component="div" size="sm">
          <FailureText failure={failure} />
        </Text>
      ) : null}
    </Stack>
  );
}
