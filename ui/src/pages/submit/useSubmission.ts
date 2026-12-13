import { useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { SubmitObjectResponse } from "../../gen/ui/v1/ui_pb";
import { describeFailure, type Operation } from "./submit";

/** 送信の状態。 */
export type Submission =
  | { state: "idle" }
  | { state: "submitting" }
  | { state: "done"; operation: Operation; result: SubmitObjectResponse }
  | { state: "failed"; message: string };

/** マニフェストを SubmitObject で送信する。送信の状態と、送信を始める submit を返す。 */
export function useSubmission() {
  const { objects } = useApi();
  const [submission, setSubmission] = useState<Submission>({ state: "idle" });
  const submit = (operation: Operation, manifest: string) => {
    setSubmission({ state: "submitting" });
    objects.submitObject({ operation, manifest }).then(
      (result) => setSubmission({ state: "done", operation, result }),
      (err: unknown) => setSubmission({ state: "failed", message: describeFailure("送信", err) }),
    );
  };
  return { submission, submit };
}
