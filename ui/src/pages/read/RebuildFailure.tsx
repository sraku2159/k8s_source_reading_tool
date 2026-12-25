import { Alert, Anchor, Stack } from "@mantine/core";
import { Link } from "react-router";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { componentPagePath } from "../component/componentPageLinks";
import { CompileErrorList } from "../overview/CompileErrorList";
import { compileErrors } from "../overview/compileErrors";
import { useLogs } from "../component/useLogs";

/**
 * 書き換えたソースでのビルドし直しの失敗。書き換えた画面で直せるように、コンパイルの誤りのファイルと行をここに出す。起動など、
 * ビルドのあとの失敗ではコンパイルの誤りがないので、理由と元の誤りだけを出す。
 */
export function RebuildFailure({
  component,
  error,
  detail = "",
}: {
  component: string;
  error: string;
  detail?: string;
}) {
  const logs = useLogs(component, "build");
  return (
    <Alert color="danger" aria-label="ビルドし直しの失敗">
      <Stack gap="xs">
        <span>{error}</span>
        <CompileErrorList errors={compileErrors(logs.lines)} />
        <ErrorDetail text={detail} />
        <Anchor component={Link} to={componentPagePath(component, ".")} size="sm">
          {component} の状態と、前のビルドに戻す方法を見る
        </Anchor>
      </Stack>
    </Alert>
  );
}
