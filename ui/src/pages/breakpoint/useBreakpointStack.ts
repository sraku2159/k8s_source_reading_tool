import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import type { Frame, FrameValues, Value } from "../../gen/common/v1/common_pb";
import { type Loadable, useFetched } from "../../api/loadable";
import type { LoadValue } from "../values/ValueTree";
import { describeBreakpointError } from "./breakpoints";
import { FailureError, plainNotice } from "../../api/failure";

/**
 * 止まっている component のスタックと値を GetBreakpointStack で読む。key（止まりのキー）が変わったら読み直す。
 * running は、読む前に component が動き出していたこと（止まったことのイベントのあとに続きを実行し始めた、デバッガを
 * 外したなど）。そのときは frames と values は空で、失敗にはしない（Issue #749）。
 */
export function useBreakpointStack(
  component: string,
  key: string,
): Loadable<{ frames: Frame[]; values: FrameValues[]; running: boolean }> {
  const { breakpoints } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      breakpoints
        .getBreakpointStack({ component }, { signal })
        .then((res) => ({ frames: res.frames, values: res.values, running: res.running })),
    [breakpoints, component],
  );
  return useFetched(key, fetch, (err) => describeBreakpointError("スタックの取得", err));
}

/** 止まっている component の値の中身を LoadBreakpointValue で読む関数。 */
export function useLoadBreakpointValue(component: string): LoadValue {
  const { breakpoints } = useApi();
  return useCallback(
    (ref: string): Promise<Value> =>
      breakpoints.loadBreakpointValue({ component, ref }).then(
        (res) => {
          if (!res.value) {
            throw new FailureError(plainNotice("中身を読めませんでした（空の応答）。"));
          }
          return res.value;
        },
        (err: unknown) => {
          throw new FailureError(describeBreakpointError("中身の読み込み", err));
        },
      ),
    [breakpoints, component],
  );
}
