import type { MessageInitShape } from "@bufbuild/protobuf";
import { useCallback, useMemo } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useReloadable, type Loadable } from "../../api/loadable";
import type { PreviewStartResponse, StartPlanSchema } from "../../gen/ui/v1/ui_pb";
import { startRequest, type StartInput } from "./kubernetesVersion";

const readFailure = (err: unknown) => readNotice("起動の見込み", err);

/** 起動のし方の入力 input で起動すると何が起きるかの見込みを読む。起動はしない。 */
export function useStartPreview({ version, pins }: StartInput): Loadable<{ preview: PreviewStartResponse }> {
  const { cluster } = useApi();
  // 指定を文字列にして、中身が変わったときだけ読み直す。
  const { pins: sources, componentPins } = startRequest({ version, pins });
  const key = JSON.stringify({ pins: sources, componentPins });
  const plan = useMemo(() => JSON.parse(key) as MessageInitShape<typeof StartPlanSchema>, [key]);
  const fetch = useCallback(
    (signal: AbortSignal) => cluster.previewStart({ plan }, { signal }).then((preview) => ({ preview })),
    [cluster, plan],
  );
  return useReloadable(fetch, readFailure).value;
}
