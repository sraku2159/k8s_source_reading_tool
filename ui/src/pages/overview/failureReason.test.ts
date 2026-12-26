import { expect, it } from "vitest";
import { describeFailureReason } from "./failureReason";

it.each([
  ["start: exited before it became ready", "準備ができる前に、プロセスが終わりました。"],
  ["start: exited right after it became ready", "準備ができた直後に、プロセスが終わりました。"],
  ["start: not ready within 2m0s: context deadline exceeded", "2分待っても、準備ができませんでした。"],
  ["start: not ready within 1m30s: context deadline exceeded", "1分30秒待っても、準備ができませんでした。"],
  ["start: not ready: context canceled", "準備ができるのを待っている途中で、起動を取りやめました。"],
  ["exited: signal: killed", "シグナル（killed）を受け取って終わりました。"],
  ["start: fork/exec /bin/etcd: permission denied", "プロセスを起動する途中でエラーが起きました。"],
])("explains %j and keeps the original", (reason, text) => {
  expect(describeFailureReason({ reason })).toEqual({ text, detail: reason });
});

it.each(["", "exited", "exited: exit status 1"])("adds nothing to the exit code for %j", (reason) => {
  expect(describeFailureReason({ reason })).toBeUndefined();
});
