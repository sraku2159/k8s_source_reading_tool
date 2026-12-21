import { Alert } from "@mantine/core";

/** 操作（置く、指定する、外すなど）に失敗したときの知らせ。message がなければ何も出さない。 */
export function ActionError({ message }: { message: string | undefined }) {
  return message ? (
    <Alert color="danger" aria-label="操作の失敗">
      {message}
    </Alert>
  ) : null;
}
