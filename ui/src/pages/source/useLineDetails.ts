import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { domainErrorKind } from "../../api/failure";
import { type Loadable, useFetched } from "../../api/loadable";
import type { FeatureGate, GetLineInfoResponse } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "./source";
import { useSourceTrace } from "./sourceTrace";

/** 周辺情報の1つの部分（行を変更した PR か、行の feature gate）の状態。 */
export type Part<T> = Loadable<{ value: T }>;

/** 行を変更した PR。リポジトリの残りの履歴をまだダウンロードしていなければ、historyMissing。 */
export type LineInfo = { response: GetLineInfoResponse } | "historyMissing";

export interface LineDetailsState {
  info: Part<LineInfo>;
  /** 行を変更した PR を読み直す。読み終わるまでは、前の結果を返す。 */
  reloadInfo: () => void;
  gates: Part<FeatureGate[]>;
}

const infoFailure = (err: unknown) => describeSourceError("この行を変更した PR の読み込み", err);
const gatesFailure = (err: unknown) => describeSourceError("この行の feature gate の読み込み", err);

/**
 * component の path（リポジトリからの相対パス）の line 行目の周辺情報を読む。行を変更した PR と、行で判定している
 * feature gate は別に問い合わせ、片方が失敗してももう片方は出す。
 */
export function useLineDetails(component: string, path: string, line: number): LineDetailsState {
  const { sources } = useApi();
  const traceId = useSourceTrace();
  const key = `${traceId}\n${component}\n${path}\n${line}`;
  const [tick, setTick] = useState(0);
  const reloadInfo = useCallback(() => setTick((t) => t + 1), []);
  const fetchInfo = useCallback(
    (signal: AbortSignal) =>
      sources.getLineInfo({ component, path, line: BigInt(line), traceId }, { signal }).then(
        (response): { value: LineInfo } => ({ value: { response } }),
        (err: unknown): { value: LineInfo } => {
          if (domainErrorKind(err) === "history-incomplete") {
            return { value: "historyMissing" };
          }
          throw err;
        },
      ),
    // tick が変わったら読み直す。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [sources, component, path, line, traceId, tick],
  );
  const fetchGates = useCallback(
    (signal: AbortSignal) =>
      sources
        .getLineFeatureGates({ component, path, line: BigInt(line), traceId }, { signal })
        .then((r) => ({ value: r.gates })),
    [sources, component, path, line, traceId],
  );
  const info = useFetched(key, fetchInfo, infoFailure);
  const gates = useFetched(key, fetchGates, gatesFailure);
  return { info, reloadInfo, gates };
}
