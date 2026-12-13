import { useState, type FormEvent } from "react";
import { Link } from "react-router";
import { traceUrl } from "../trace/traceList";
import { defaultRuns, maxRuns, parseRuns, type MeasurementStatus } from "./overhead";
import type { useOverheadMeasurement } from "./useOverheadMeasurement";

/**
 * 追跡のオーバーヘッドを測る（docs/requirements.md の手順2、#396）。送信と同じマニフェストを、追跡しないで runs 回、
 * 追跡して runs 回送り、変化が落ち着くまでの時間の差を測る。結果は記録したトレースに入るので、終わったら
 * そのトレースへのリンクを出す。記録の途中（busy）は測れないので、ボタンを押せなくする。
 */
export function OverheadMeasure({
  manifest,
  busy,
  measurement,
}: {
  manifest: string;
  busy: boolean;
  measurement: ReturnType<typeof useOverheadMeasurement>;
}) {
  const [runsText, setRunsText] = useState(String(defaultRuns));
  const runs = parseRuns(runsText);
  const { status, starting, startError, start, refresh } = measurement;
  const running = status.state === "running";
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (runs !== undefined) {
      start(manifest, runs);
    }
  };
  return (
    <form aria-label="追跡のオーバーヘッドを測る" onSubmit={onSubmit}>
      <h2>追跡のオーバーヘッドを測る</h2>
      <p>
        エディタのマニフェストを、追跡しないときと追跡するときに同じ回数ずつ送ります。送ってから watch
        で新しい変化が来なくなるまでの時間を測り、2つの時間の差を出します。追跡するときの1回目だけをトレースに残し、ほかに作ったオブジェクトは消します。
      </p>
      <label>
        それぞれ送る回数（1〜{maxRuns}、デフォルト {defaultRuns}）
        <input
          type="number"
          min={1}
          max={maxRuns}
          value={runsText}
          onChange={(e) => setRunsText(e.target.value)}
          aria-invalid={runs === undefined}
        />
      </label>
      {runs === undefined ? <p role="alert">送る回数は 1〜{maxRuns} の整数で入れてください。</p> : null}
      <button type="submit" disabled={busy || running || starting || runs === undefined || manifest.trim() === ""}>
        測る
      </button>
      {startError ? <p role="alert">{startError}</p> : null}
      <MeasurementView status={status} refresh={refresh} />
    </form>
  );
}

function MeasurementView({ status, refresh }: { status: MeasurementStatus; refresh: () => void }) {
  switch (status.state) {
    case "unknown":
      return status.message ? (
        <p role="alert" aria-label="オーバーヘッドの測定の状態">
          {status.message}{" "}
          <button type="button" onClick={refresh}>
            読み直す
          </button>
        </p>
      ) : null;
    case "idle":
      return null;
    case "running":
      return (
        <p aria-label="オーバーヘッドの測定の状態">
          {status.name} を {status.runs} 回ずつ送って測っています。終わるまで、送信と測定はできません。
        </p>
      );
    case "succeeded":
      return (
        <p aria-label="オーバーヘッドの測定の状態">
          {status.name} を {status.runs} 回ずつ送って測り終えました。{" "}
          <Link to={traceUrl(status.traceId)}>結果のトレース {status.traceId}</Link>
        </p>
      );
    case "failed":
      return (
        <p role="alert" aria-label="オーバーヘッドの測定の状態">
          {status.name} のオーバーヘッドの測定に失敗しました: {status.error}
          {status.traceId ? (
            <>
              {" "}
              <Link to={traceUrl(status.traceId)}>記録したトレース {status.traceId}</Link>
            </>
          ) : null}
        </p>
      );
  }
}
