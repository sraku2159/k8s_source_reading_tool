import { useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { RecordingStartFailure, SubmitObjectResponse } from "../../gen/ui/v1/ui_pb";
import {
  describeFailure,
  evictedCaptures,
  failedRecording,
  recordingFailures,
  type FailedRecording,
  type Operation,
} from "./submit";
import { originalError, type FailureNotice } from "../../api/failure";

/** 送ったもの。記録を始められなかったとき、同じものを記録なしで送り直すために覚えておく。 */
export type SubmittedManifest = { operation: Operation; manifest: string };

/** 送信の状態。 */
export type Submission =
  | { state: "idle" }
  | { state: "submitting" }
  | { state: "done"; operation: Operation; withoutRecording: boolean; result: SubmitObjectResponse }
  // recording は、この送信のために始めた記録。evicted は、失敗する前に、空きを作るために消したスナップショットの ID。
  | { state: "failed"; failure: FailureNotice; recording?: FailedRecording; evicted: string[] }
  // 記録を始められなかったので送らなかった（docs/decisions/0020-submit-when-recording-fails.md の案3）。
  // detail はバックエンドのエラーの文そのまま。evicted は failed と同じ。
  | {
      state: "notRecorded";
      failures: RecordingStartFailure[];
      detail: string;
      submitted: SubmittedManifest;
      evicted: string[];
    };

/**
 * マニフェストを SubmitObject で送信する。送信の状態と、送信を始める submit を返す。デフォルトでは、記録を始められないと
 * バックエンドは送らずに理由を返す。withoutRecording を選んだときだけ、記録なしで送る。goalId があれば、記録したトレースを
 * そのゴールに入れる（docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。evictCaptures を選ぶと、記録を始める直前に、
 * スナップショットの空きが足りないコンポーネントで古いものを消す（docs/decisions/0033-capture-space.md）。
 */
export function useSubmission(goalId = "") {
  const { objects } = useApi();
  const [submission, setSubmission] = useState<Submission>({ state: "idle" });
  const submit = (operation: Operation, manifest: string, withoutRecording = false, evictCaptures = false) => {
    setSubmission({ state: "submitting" });
    objects.submitObject({ operation, manifest, withoutRecording, goalId, evictCaptures }).then(
      (result) => setSubmission({ state: "done", operation, withoutRecording, result }),
      (err: unknown) => setSubmission(failed(err, { operation, manifest })),
    );
  };
  return { submission, submit };
}

/** 送信のエラー err を、送信の状態にする。記録を始められなかったときは、理由と送ったものを持たせる。 */
function failed(err: unknown, submitted: SubmittedManifest): Submission {
  const failures = recordingFailures(err);
  const evicted = evictedCaptures(err);
  if (failures.length > 0) {
    return { state: "notRecorded", failures, detail: originalError(err), submitted, evicted };
  }
  return { state: "failed", failure: describeFailure("送信", err), recording: failedRecording(err), evicted };
}
