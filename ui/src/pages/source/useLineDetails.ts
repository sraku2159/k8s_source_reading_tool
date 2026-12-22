import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { type Loadable, useFetched } from "../../api/loadable";
import type { FeatureGate, GetLineInfoResponse } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "./source";
import { useSourceTrace } from "./sourceTrace";

/** 周辺情報の1つの部分（行を変更した PR か、行の feature gate）の状態。 */
export type Part<T> = Loadable<{ value: T }>;

export interface LineDetailsState {
  info: Part<GetLineInfoResponse>;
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
  const fetchInfo = useCallback(
    (signal: AbortSignal) =>
      sources.getLineInfo({ component, path, line: BigInt(line), traceId }, { signal }).then((value) => ({ value })),
    [sources, component, path, line, traceId],
  );
  const fetchGates = useCallback(
    (signal: AbortSignal) =>
      sources
        .getLineFeatureGates({ component, path, line: BigInt(line), traceId }, { signal })
        .then((r) => ({ value: r.gates })),
    [sources, component, path, line, traceId],
  );
  return { info: useFetched(key, fetchInfo, infoFailure), gates: useFetched(key, fetchGates, gatesFailure) };
}
