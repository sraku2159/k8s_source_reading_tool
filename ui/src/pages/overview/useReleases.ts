import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { errorText } from "../../api/failure";
import { useReloadable, type Loadable } from "../../api/loadable";
import type { ListReleasesResponse } from "../../gen/ui/v1/release_pb";

/** 正式リリースの一覧を読んだ結果。checking は、いま読んでいること、check は、GitHub に確かめ直すこと。 */
export interface Releases {
  value: Loadable<{ list: ListReleasesResponse }>;
  checking: boolean;
  check: () => void;
}

/** 正式リリースの一覧を読む。確かめ直しているあいだは、前の一覧を出したままにする。 */
export function useReleases(): Releases {
  const { releases } = useApi();
  const [request, setRequest] = useState({ refresh: false });
  const [answered, setAnswered] = useState<typeof request>();
  const fetch = useCallback(
    (signal: AbortSignal) =>
      releases
        .listReleases(request, { signal })
        .then((list) => ({ list }))
        .finally(() => {
          if (!signal.aborted) {
            setAnswered(request);
          }
        }),
    [releases, request],
  );
  const { value } = useReloadable(fetch, errorText);
  const check = useCallback(() => setRequest({ refresh: true }), []);
  return { value, checking: answered !== request, check };
}
