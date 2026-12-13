import { useEffect, useEffectEvent, useState, type FormEvent } from "react";
import { Link } from "react-router";
import type { ObjectKind, SubmitObjectResponse } from "../../gen/ui/v1/ui_pb";
import { traceListUrl, traceUrl } from "../trace/traceList";
import { useRecording, type RecordingStatus } from "../trace/useRecording";
import { OverheadMeasure } from "../overhead/OverheadMeasure";
import { useOverheadMeasurement } from "../overhead/useOverheadMeasurement";
import { ManifestForm } from "./ManifestForm";
import { describeRecordingFailure, kindKey, kindLabel, operations, type Operation } from "./submit";
import { useKindTemplate } from "./useKindTemplate";
import { useObjectKinds, type KindList } from "./useObjectKinds";
import { useSubmission, type Submission, type SubmittedManifest } from "./useSubmission";
import { YamlEditor } from "./YamlEditor";

/**
 * データの送信。種類を選ぶとテンプレートをエディタに読み込み、編集した YAML を、選んだ操作（作成、更新、削除）で
 * 送信する。CRD の種類も同じに扱う。種類を選び直すと、エディタの中身はその種類のテンプレートに入れ替わる。
 * YAML のエディタとフォームは、どちらも同じ YAML の文字（manifest）を編集する。フォームは YAML から読んで出すので、
 * 片方の変更はもう片方にそのまま出る。
 * 同じマニフェストで、追跡のオーバーヘッドも測れる（OverheadMeasure）。
 */
export function SubmitPage() {
  const list = useObjectKinds();
  const [selected, setSelected] = useState<ObjectKind>();
  const [manifest, setManifest] = useState("");
  const [operation, setOperation] = useState<Operation>("create");
  const { template, load } = useKindTemplate(setManifest);
  const { submission, submit } = useSubmission();
  const recording = useRecording({ active: selected !== undefined || submission.state !== "idle" });
  const measurement = useOverheadMeasurement();
  const recordingBusy = recording.status.state === "recording";
  // オーバーヘッドを測っている途中は、測るための送信と混ざらないよう送信を待つ。
  const busy = recordingBusy || measurement.status.state === "running";
  // 送信で記録が始まるので、送信が終わったらすぐ読み直す（間隔を待たずに送信を待たせ、トレースへのリンクを出す）。
  const refreshRecording = useEffectEvent(recording.refresh);
  useEffect(() => {
    if (submission.state === "done") {
      refreshRecording();
    }
  }, [submission]);
  const schema = template.state === "loaded" ? template.schema : undefined;

  const choose = (kind: ObjectKind) => {
    setSelected(kind);
    load(kind);
  };
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    submit(operation, manifest);
  };

  return (
    <section>
      <h1>データの送信</h1>
      <KindPicker list={list} selected={selected} onChoose={choose} />
      {template.state === "loading" ? <p>テンプレートを取得中</p> : null}
      {template.state === "error" ? <p role="alert">{template.message}</p> : null}
      {selected ? (
        <div style={{ display: "grid", gridTemplateColumns: "minmax(0, 3fr) minmax(0, 2fr)", gap: "1rem" }}>
          <div>
            <form aria-label="送信" onSubmit={onSubmit}>
              <YamlEditor
                label="マニフェスト"
                value={manifest}
                onChange={setManifest}
                schema={schema}
                schemaId={kindKey(selected)}
              />
              <OperationPicker value={operation} onChange={setOperation} />
              <button type="submit" disabled={busy || submission.state === "submitting" || manifest.trim() === ""}>
                送信
              </button>
              <RecordingNotice status={recording.status} stop={recording.stop} stopError={recording.stopError} />
            </form>
            <OverheadMeasure manifest={manifest} busy={recordingBusy} measurement={measurement} />
          </div>
          {/* フォームのフィールドで Enter を押しても送信しないよう、送信の form の外に置く。 */}
          <ManifestForm label="フォーム" value={manifest} onChange={setManifest} schema={schema} />
        </div>
      ) : null}
      <SubmissionView
        submission={submission}
        recording={recording.status}
        resendWithoutRecording={(s) => submit(s.operation, s.manifest, true)}
      />
    </section>
  );
}

/**
 * 記録の途中なら、記録が終わるまで送信を待つことと、止めるボタンを出す。記録の途中に送ると、2つ目以降の送信は
 * 1つ目の記録に入り、送信したデータに関係しない処理として隠れる（1回の送信を1つのトレースにするため）。
 */
function RecordingNotice({
  status,
  stop,
  stopError,
}: {
  status: RecordingStatus;
  stop: () => void;
  stopError: string | undefined;
}) {
  return (
    <>
      {status.state === "recording" ? (
        <p aria-label="記録の状態">
          記録中です（<Link to={traceUrl(status.traceId)}>トレース {status.traceId}</Link>
          ）。続けて送ると同じトレースに入るので、記録が終わるまで送信を待ちます。{" "}
          <button type="button" onClick={stop}>
            記録を止める
          </button>
        </p>
      ) : null}
      {stopError ? <p role="alert">{stopError}</p> : null}
    </>
  );
}

function KindPicker({
  list,
  selected,
  onChoose,
}: {
  list: KindList;
  selected: ObjectKind | undefined;
  onChoose: (kind: ObjectKind) => void;
}) {
  switch (list.state) {
    case "loading":
      return <p>種類を取得中</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.kinds.length === 0) {
        return <p>送信できる種類がありません。クラスタが動いているか確かめてください。</p>;
      }
      return (
        <label>
          種類
          <select
            value={selected ? kindKey(selected) : ""}
            onChange={(e) => {
              const kind = list.kinds.find((k) => kindKey(k) === e.target.value);
              if (kind) {
                onChoose(kind);
              }
            }}
          >
            <option value="" disabled>
              種類を選んでください
            </option>
            {list.kinds.map((k) => (
              <option key={kindKey(k)} value={kindKey(k)}>
                {kindLabel(k)}
              </option>
            ))}
          </select>
        </label>
      );
  }
}

function OperationPicker({ value, onChange }: { value: Operation; onChange: (op: Operation) => void }) {
  return (
    <fieldset>
      <legend>操作</legend>
      {operations.map((op) => (
        <label key={op.value}>
          <input
            type="radio"
            name="operation"
            value={op.value}
            checked={value === op.value}
            onChange={() => onChange(op.value)}
          />
          {op.label}
        </label>
      ))}
    </fieldset>
  );
}

function SubmissionView({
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
