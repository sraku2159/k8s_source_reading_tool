import type { FailureNotice } from "../api/failure";
import { FailureAlert } from "./FailureAlert";

/** 操作（置く、指定する、外すなど）に失敗したときの知らせ。failure がなければ何も出さない。 */
export function ActionError({ failure }: { failure: FailureNotice | undefined }) {
  return <FailureAlert failure={failure} label="操作の失敗" />;
}
