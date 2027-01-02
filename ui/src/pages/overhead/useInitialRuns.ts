import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useReloadable } from "../../api/loadable";
import { NumberSettingId } from "../../gen/ui/v1/settings_pb";
import { fallbackRuns } from "./overhead";

const readFailure = (err: unknown) => readNotice("ツールの設定", err);

/**
 * 送る回数の初めの値を、ツールの設定から読む。読み終えるまでと読めなかったときは fallbackRuns を返す。読めなくても、入力に出した回数で
 * 測れるので、エラーは出さない。
 */
export function useInitialRuns(): number {
  const { toolSettings } = useApi();
  const fetch = useCallback((signal: AbortSignal) => toolSettings.getToolSettings({}, { signal }), [toolSettings]);
  const { value } = useReloadable(fetch, readFailure);
  const numbers = value.state === "loaded" ? value.numbers : [];
  return numbers.find((n) => n.id === NumberSettingId.OVERHEAD_RUNS)?.value ?? fallbackRuns;
}
