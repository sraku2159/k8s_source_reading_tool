import { Alert, Anchor, Stack } from "@mantine/core";
import { Link } from "react-router";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { componentPagePath } from "../component/componentPageLinks";
import type { RebuildCause } from "../component/settings";
import { BuildLogCause } from "../overview/BuildFailureAlert";
import type { FailureNotice } from "../../api/failure";

/**
 * 書き換えたソースでのビルドし直しの失敗。cause は原因を読める所。ビルドの失敗なら、書き換えた画面で直せるように、
 * コンパイルの誤りのファイルと行か、ビルドのログの最後の行をここに出す。起動の失敗の原因（終了コードとログ、止め終えられないプロセス）は、コンポーネントの
 * ページに出る。
 */
export function RebuildFailure({
  component,
  failure,
  cause,
}: {
  component: string;
  failure: FailureNotice;
  cause?: RebuildCause;
}) {
  return (
    <Alert color="danger" aria-label="ビルドし直しの失敗">
      <Stack gap="xs">
        <span>{failure.text}</span>
        {cause === "build" ? <BuildLogCause name={component} /> : null}
        <ErrorDetail text={failure.detail} />
        <Anchor component={Link} to={componentPagePath(component, ".")} size="sm">
          {cause === "start" || cause === "stop"
            ? `${component} を起動し直せなかった原因を見る`
            : `${component} の状態と、前のビルドに戻す方法を見る`}
        </Anchor>
      </Stack>
    </Alert>
  );
}
