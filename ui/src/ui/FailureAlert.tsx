import { Alert } from "@mantine/core";
import type { FailureNotice } from "../api/failure";
import { ErrorDetail } from "./ErrorDetail";

/** 失敗の知らせ。理由は日本語の文で出し、元のエラー（英語）は開いたときだけ見せる。failure がなければ何も出さない。 */
export function FailureAlert({ failure, label }: { failure: FailureNotice | undefined; label?: string }) {
  return failure ? (
    <Alert color="danger" aria-label={label}>
      <FailureText failure={failure} />
    </Alert>
  ) : null;
}

/** 失敗の知らせの中身。色の付いた面で囲まない所や、ほかの文やボタンと並べる所で使う。 */
export function FailureText({ failure }: { failure: FailureNotice }) {
  return (
    <>
      {failure.text}
      <ErrorDetail text={failure.detail} />
    </>
  );
}
