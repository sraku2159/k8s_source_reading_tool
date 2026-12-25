import { Alert } from "@mantine/core";
import type { FailureNotice } from "../api/failure";
import { ErrorDetail } from "./ErrorDetail";

/**
 * 操作（置く、指定する、外すなど）に失敗したときの知らせ。message がなければ何も出さない。元の誤りを分けた知らせ（FailureNotice）
 * なら、元の誤りは開いたときだけ見せる。
 */
export function ActionError({ message }: { message: string | FailureNotice | undefined }) {
  if (!message) {
    return null;
  }
  const { text, detail } = typeof message === "string" ? { text: message, detail: "" } : message;
  return (
    <Alert color="danger" aria-label="操作の失敗">
      {text}
      <ErrorDetail text={detail} />
    </Alert>
  );
}
