import type { MessageInitShape } from "@bufbuild/protobuf";
import { useCallback } from "react";
import { useApi } from "../../api/ApiProvider";
import { readNotice } from "../../api/failure";
import { useReloadable, type Loadable } from "../../api/loadable";
import { useStepsEnded } from "../../cluster/useStepsEnded";
import type { StartPlanSchema, VersionSkew } from "../../gen/ui/v1/ui_pb";

const readFailure = (err: unknown) => readNotice("バージョンの組み合わせ", err);

/** これから起動するときの参照先の指定。 */
export type StartPlan = MessageInitShape<typeof StartPlanSchema>;

/**
 * バージョンの組み合わせを公式の範囲と比べた結果。plan があれば、その指定で起動したときの組み合わせ、なければ最後の起動の
 * 組み合わせを調べる。取り出したソースから分かることが増えるので、起動の手順が終わるたびと、イベントが欠けたときに読み直す。
 * plan は、調べ直したいときだけ変わるものを渡す。
 */
export function useVersionSkew(plan?: StartPlan): Loadable<{ results: readonly VersionSkew[] }> {
  const { features } = useApi();
  const fetch = useCallback(
    (signal: AbortSignal) => features.checkVersionSkew({ plan }, { signal }).then(({ results }) => ({ results })),
    [features, plan],
  );
  const { value, reload } = useReloadable(fetch, readFailure);
  useStepsEnded(reload);
  return value;
}
