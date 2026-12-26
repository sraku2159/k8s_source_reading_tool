import { useCallback, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { originalError, readNotice } from "../../api/failure";
import { useReloadable } from "../../api/loadable";
import type { ListReleasesResponse } from "../../gen/ui/v1/release_pb";

/**
 * 正式リリースの一覧。list は、最後に読めた一覧（まだ読めていなければ undefined）、failure は、最後の読み込みが失敗したときの元のエラー、
 * checking は、いま読んでいること、check は、GitHub に確かめ直すこと。
 */
export interface Releases {
  list: ListReleasesResponse | undefined;
  failure: string | undefined;
  checking: boolean;
  check: () => void;
}

const readFailure = (err: unknown) => readNotice("正式リリースの一覧", err);

/** 正式リリースの一覧を読む。確かめ直しているあいだと、確かめ直すのに失敗したあとも、前の一覧を出したままにする。 */
export function useReleases(): Releases {
  const { releases } = useApi();
  const [request, setRequest] = useState({ refresh: false });
  const last = useRef<ListReleasesResponse>(undefined);
  const fetch = useCallback(
    (signal: AbortSignal) =>
      releases.listReleases(request, { signal }).then(
        (list) => {
          if (!signal.aborted) {
            last.current = list;
          }
          return { request, list, failure: undefined };
        },
        (err: unknown) => ({ request, list: last.current, failure: originalError(err) }),
      ),
    [releases, request],
  );
  const { value } = useReloadable<{
    request: typeof request;
    list: ListReleasesResponse | undefined;
    failure: string | undefined;
  }>(fetch, readFailure);
  const check = useCallback(() => setRequest({ refresh: true }), []);
  const read = value.state === "loaded" ? value : undefined;
  return { list: read?.list, failure: read?.failure, checking: read?.request !== request, check };
}
