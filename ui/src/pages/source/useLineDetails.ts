import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import type { FeatureGate, GetLineInfoResponse } from "../../gen/ui/v1/ui_pb";
import { describeSourceError } from "./source";

/** 周辺情報の1つの部分（行を変更した PR か、行の feature gate）の状態。 */
export type Part<T> = { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; value: T };

export interface LineDetailsState {
  info: Part<GetLineInfoResponse>;
  gates: Part<FeatureGate[]>;
}

/**
 * component の path（リポジトリからの相対パス）の line 行目の周辺情報を読む。行を変更した PR と、行で判定している
 * feature gate は別に問い合わせ、片方が失敗してももう片方は出す。行を変えるときは、呼ぶ部品を key で作り直す。
 */
export function useLineDetails(component: string, path: string, line: number): LineDetailsState {
  const { sources } = useApi();
  const [info, setInfo] = useState<Part<GetLineInfoResponse>>({ state: "loading" });
  const [gates, setGates] = useState<Part<FeatureGate[]>>({ state: "loading" });
  useEffect(() => {
    const controller = new AbortController();
    const options = { signal: controller.signal };
    const request = { component, path, line: BigInt(line) };
    const settle =
      <T>(set: (p: Part<T>) => void, action: string) =>
      (p: Promise<T>) =>
        p.then(
          (value) => {
            if (!controller.signal.aborted) {
              set({ state: "loaded", value });
            }
          },
          (err: unknown) => {
            if (!controller.signal.aborted) {
              set({ state: "failed", message: describeSourceError(action, err) });
            }
          },
        );
    void settle(setInfo, "この行を変更した PR の読み込み")(sources.getLineInfo(request, options));
    void settle(
      setGates,
      "この行の feature gate の読み込み",
    )(sources.getLineFeatureGates(request, options).then((r) => r.gates));
    return () => controller.abort();
  }, [sources, component, path, line]);
  return { info, gates };
}
