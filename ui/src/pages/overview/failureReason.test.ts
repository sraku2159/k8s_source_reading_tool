import { expect, it } from "vitest";
// バックエンドのテスト（componentruntime/process の TestFailureReasonsMatchTheScreen）が、本物のプロセスから出た文と比べるのと同じ表。
import { failures } from "../../../../internal/adapter/componentruntime/process/testdata/reasons.json";
import { describeFailureReason } from "./failureReason";

it.each(failures)("explains a process that $name", ({ reason, text }) => {
  expect(describeFailureReason({ reason })).toEqual(text === null ? undefined : { text, detail: reason });
});

it.each([
  ["start: exited right after it became ready", "準備ができた直後に、プロセスが終わりました。"],
  ["start: not ready within 2m0s: context deadline exceeded", "2分待っても、準備ができませんでした。"],
  ["start: not ready within 1m30s: context deadline exceeded", "1分30秒待っても、準備ができませんでした。"],
])("explains %j and keeps the original", (reason, text) => {
  expect(describeFailureReason({ reason })).toEqual({ text, detail: reason });
});

it.each(["", "exited"])("adds nothing to the exit code for %j", (reason) => {
  expect(describeFailureReason({ reason })).toBeUndefined();
});
