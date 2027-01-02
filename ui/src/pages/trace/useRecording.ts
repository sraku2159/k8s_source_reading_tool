import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { domainErrorKind, failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";
import type { SubmittedObject } from "../../gen/trace/v1/trace_pb";
import type { RecordingEnd } from "../../gen/ui/v1/ui_pb";

/**
 * 記録の停止のエラーの種類ごとの理由。deadline_exceeded は、バックエンドが記録を終えるのを待つあいだに時間が切れたことで、
 * 記録はそのあとも終わる（usecase の Tracing.Stop）。
 */
const stopReasons: FailureReasons = {
  [Code.DeadlineExceeded]: "記録が終わるのを待つあいだに時間が切れました。記録はこのあと終わります",
};

/**
 * 記録の開始のエラーの種類ごとの理由。failed_precondition は、追跡するプロセスがないこと（domain.ErrNotReady）。
 * tracefs がないときも failed_precondition だが、それはエラーのメタデータで見分ける（failure.ts の domainReasons）。
 */
const startReasons: FailureReasons = {
  [Code.FailedPrecondition]: "動いているコンポーネントがないので、記録を始められません",
  [Code.NotFound]: "選んだゴールが見つかりません。ほかのタブで消したかもしれません",
};

/** 観測するコンポーネントのプロセスがどれも終わっているとき（domain.ErrComponentNotRunning）の、記録の開始のエラーの理由。 */
const allExitedReasons: FailureReasons = {
  ...startReasons,
  [Code.FailedPrecondition]:
    "観測するコンポーネントのプロセスが、どれも終わっています。クラスタを起動し直してから、もう一度記録してください",
};

/**
 * 記録の開始（StartRecording）のエラーを、画面に出す文にする。ほかの記録が途中のとき（already_exists）は、その記録を
 * 出せばよいので失敗とせず、undefined を返す。
 */
export function startFailureNotice(err: unknown): FailureNotice | undefined {
  if (ConnectError.from(err).code === Code.AlreadyExists) {
    return undefined;
  }
  const allExited = domainErrorKind(err) === "component-not-running";
  return failureNotice("記録の開始", err, allExited ? allExitedReasons : startReasons);
}

/**
 * 記録の停止（StopRecording）のエラーを、画面に出す文にする。止める前に記録が終わっていたとき（not_found）は、
 * 止まっているので失敗とせず、undefined を返す。
 */
export function stopFailureNotice(err: unknown): FailureNotice | undefined {
  if (ConnectError.from(err).code === Code.NotFound) {
    return undefined;
  }
  return failureNotice("記録の停止", err, stopReasons);
}

/**
 * 記録の状態。unknown は、まだ読んでいないか、読めなかったこと（読めなかったときだけ message がある）。last は、最後に
 * 終わった記録（バックエンドを起動してから終わった記録がなければない）。object は記録の途中のトレースの送信した
 * オブジェクトで、送信を待たずに始めた記録と起動の記録では名前が空。startup は、起動の記録で起動するコンポーネント。exited は、
 * 記録を始めたときにプロセスが終わっていたので飛ばしたコンポーネント。
 */
export type RecordingStatus =
  | { state: "unknown"; failure?: FailureNotice }
  | { state: "idle"; last?: RecordingEnd }
  | {
      state: "recording";
      traceId: string;
      object?: SubmittedObject;
      startup: readonly string[];
      exited: readonly string[];
      last?: RecordingEnd;
    };

/** GetRecording の応答を、記録の状態に直す。 */
export function toRecordingStatus(res: {
  recording: boolean;
  traceId: string;
  object?: SubmittedObject;
  startup: readonly string[];
  exited: readonly string[];
  lastEnded?: RecordingEnd;
}): RecordingStatus {
  return res.recording
    ? {
        state: "recording",
        traceId: res.traceId,
        object: res.object,
        startup: res.startup,
        exited: res.exited,
        last: res.lastEnded,
      }
    : { state: "idle", last: res.lastEnded };
}

/** トレース traceId の記録の終わり。最後に終わった記録がほかのトレースのものか、分からなければ undefined。 */
export function endOf(traceId: string, status: RecordingStatus): RecordingEnd | undefined {
  return status.state !== "unknown" && status.last?.traceId === traceId ? status.last : undefined;
}

/** トレース traceId の記録が終わったか。記録の状態が分からないうちは、終わったとみなさない。 */
export function recordingEnded(traceId: string, status: RecordingStatus): boolean {
  switch (status.state) {
    case "unknown":
      return false;
    case "idle":
      return true;
    case "recording":
      return status.traceId !== traceId;
  }
}

export interface UseRecordingOptions {
  /** 読むか。false のあいだは読まない。 */
  active?: boolean;
  /** 一度だけ読むか。true なら、間隔を置いて読み直さない。 */
  once?: boolean;
  /** 読み直す間隔（ミリ秒）。記録の終わりを知らせるイベントがないので、間隔を置いて GetRecording で読む。 */
  intervalMs?: number;
}

/** 記録の状態と、記録を始める操作、止める操作。 */
export type Recording = ReturnType<typeof useRecording>;

/**
 * 記録の途中かどうかを、GetRecording で間隔を置いて読む。refresh はすぐ読み直し、start は送信を待たずに記録を始めて
 * （StartRecording）読み直し、stop は記録を止めて（StopRecording）読み直す。pending は、start か stop の応答を
 * 待っているあいだ true になる。
 * 読めなかったときは unknown にし、読み直しは続ける（古いバックエンドでも、送信を止めたままにしないため）。
 */
export function useRecording({ active = true, once = false, intervalMs = 2000 }: UseRecordingOptions = {}) {
  const { traces } = useApi();
  const [status, setStatus] = useState<RecordingStatus>({ state: "unknown" });
  const [startError, setStartError] = useState<FailureNotice>();
  const [stopError, setStopError] = useState<FailureNotice>();
  const [pending, setPending] = useState(false);
  const [tick, setTick] = useState(0);

  const read = useCallback(
    (signal: AbortSignal) =>
      traces.getRecording({}, { signal }).then(
        (res) => {
          if (!signal.aborted) {
            setStatus(toRecordingStatus(res));
          }
        },
        (err: unknown) => {
          if (!signal.aborted) {
            setStatus({ state: "unknown", failure: failureNotice("記録の状態の取得", err) });
          }
        },
      ),
    [traces],
  );

  useEffect(() => {
    if (!active) {
      return;
    }
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const loop = () => {
      void read(controller.signal).then(() => {
        if (!controller.signal.aborted && !once) {
          timer = setTimeout(loop, intervalMs);
        }
      });
    };
    loop();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [active, once, intervalMs, read, tick]);

  /** request を送り、エラーを failure で文にして返す（失敗でなければ undefined）。応答を待つあいだは pending にし、終わったら読み直す。 */
  const send = (request: () => Promise<unknown>, failure: (err: unknown) => FailureNotice | undefined) => {
    setStartError(undefined);
    setStopError(undefined);
    setPending(true);
    return request()
      .then(
        () => undefined,
        (err: unknown) => failure(err),
      )
      .then((message) => {
        setPending(false);
        setTick((t) => t + 1);
        return message;
      });
  };
  /** goalId を渡すと、始めたトレースをそのゴールに入れる（空ならどのゴールにも入れない）。 */
  const start = (goalId = "") => {
    void send(() => traces.startRecording({ goalId }), startFailureNotice).then(setStartError);
  };
  const stop = () => {
    void send(() => traces.stopRecording({}), stopFailureNotice).then(setStopError);
  };
  const refresh = () => setTick((t) => t + 1);
  return { status, refresh, start, stop, startError, stopError, pending };
}
