import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { stepValuesErrorState, type StepValuesState } from "./stepValues";

/**
 * トレース traceId のステップ stepId の値（スタックの各フレームの引数とローカル変数）を GetStepValues で読む。
 * 記録の途中（recording）は読まない。値は記録が終わってトレースが保存されてから読めるので、recording が false に
 * なったら読む。
 */
export function useStepValues(traceId: string, stepId: string, recording: boolean): StepValuesState {
  const { traces } = useApi();
  const [fetched, setFetched] = useState<{ key: string; state: StepValuesState }>();
  const key = `${traceId}\n${stepId}`;

  useEffect(() => {
    if (recording) {
      return;
    }
    const controller = new AbortController();
    traces.getStepValues({ traceId, stepId }, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: res.values ? { state: "loaded", values: res.values } : { state: "none" } });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: stepValuesErrorState(err) });
        }
      },
    );
    return () => controller.abort();
  }, [traces, traceId, stepId, key, recording]);

  if (recording) {
    return { state: "recording" };
  }
  // 別のステップの読み込みの結果は使わない。
  return fetched?.key === key ? fetched.state : { state: "loading" };
}
