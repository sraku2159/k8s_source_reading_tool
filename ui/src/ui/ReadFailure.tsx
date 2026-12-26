import { Alert } from "@mantine/core";
import { ErrorDetail } from "./ErrorDetail";

/** what（例: コンポーネントの一覧）を読めなかったことの知らせ。元の誤り detail（英語）は、開いたときだけ見せる。 */
export function ReadFailure({ what, detail }: { what: string; detail: string }) {
  return (
    <Alert color="danger">
      {what}を読めませんでした。
      <ErrorDetail text={detail} />
    </Alert>
  );
}
