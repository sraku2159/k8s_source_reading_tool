import { Link } from "react-router";
import type { SubmitObjectResponse } from "../../gen/ui/v1/ui_pb";
import { traceListUrl, traceUrl } from "../trace/traceList";
import type { RecordingStatus } from "../trace/useRecording";
import { describeRecordingFailure, kindLabel, operations, type Operation } from "./submit";
import type { Submission, SubmittedManifest } from "./useSubmission";

/**
 * 送信の進み具合と結果。記録を始められなかったときは理由と、同じマニフェストを記録なしで送り直すボタンを出す。
 * 送り終えたら、送ったオブジェクトとトレースへのリンクを出す。
 */
export function SubmissionView({
  submission,
  recording,
  resendWithoutRecording,
}: {
  submission: Submission;
  recording: RecordingStatus;
  resendWithoutRecording: (submitted: SubmittedManifest) => void;
}) {
  switch (submission.state) {
    case "idle":
      return null;
    case "submitting":
      return <p>送信中</p>;
    case "failed":
      return (
        <p role="alert" aria-label="送信の失敗">
          {submission.message}
        </p>
      );
    case "notRecorded":
      return (
        <section role="alert" aria-label="記録を始められなかった">
          <p>記録を始められなかったので、送信しませんでした。</p>
          <ul aria-label="記録を始められなかった理由">
            {submission.failures.map((f, i) => (
              <li key={i}>{describeRecordingFailure(f)}</li>
            ))}
          </ul>
          <p>詳しく: {submission.message}</p>
          {/* 送った同じマニフェストを、記録なしで送り直す。エディタの今の中身ではない（送ったものと理由を対にするため）。 */}
          <p>
            記録しないで送ると、この送信のトレースは残りません。{" "}
            <button type="button" onClick={() => resendWithoutRecording(submission.submitted)}>
              記録なしで送る
            </button>
          </p>
        </section>
      );
    case "done":
      return (
        <SubmitResult
          operation={submission.operation}
          withoutRecording={submission.withoutRecording}
          result={submission.result}
          recording={recording}
        />
      );
  }
}

function SubmitResult({
  operation,
  withoutRecording,
  result,
  recording,
}: {
  operation: Operation;
  withoutRecording: boolean;
  result: SubmitObjectResponse;
  recording: RecordingStatus;
}) {
  const label = operations.find((op) => op.value === operation)?.label ?? operation;
  return (
    <section aria-label="送信の結果">
      <h2>{label}しました</h2>
      {withoutRecording ? <p>記録なしで送ったので、この送信のトレースはありません。</p> : null}
      <dl>
        <dt>種類</dt>
        <dd>{result.kind ? kindLabel(result.kind) : ""}</dd>
        <dt>namespace</dt>
        <dd>{result.namespace || "（なし）"}</dd>
        <dt>名前</dt>
        <dd>{result.name}</dd>
        <dt>uid</dt>
        <dd>{result.uid}</dd>
        <dt>resourceVersion</dt>
        <dd>{result.resourceVersion}</dd>
      </dl>
      {/* 送信とトレースの対応は応答にないので、記録の途中ならそのトレースを、そうでなければ送信した種類で絞った
          トレースの一覧を開く。送信の直後は、送信で始まった記録の途中のはず。 */}
      {withoutRecording ? null : (
        <p>
          {recording.state === "recording" ? (
            <>
              <Link to={traceUrl(recording.traceId)}>記録中のトレースを見る</Link>
              {" ・ "}
            </>
          ) : null}
          <Link to={traceListUrl(result.kind?.kind)}>この種類のトレースを見る</Link>
        </p>
      )}
    </section>
  );
}
