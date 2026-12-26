import { Code } from "@connectrpc/connect";
import { useCallback, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { failureMessage, type FailureReasons } from "../../api/failure";
import { useAction, useReloadable } from "../../api/loadable";
import type { ComponentFeatures } from "../../gen/ui/v1/ui_pb";
import { shortCommit } from "../source/source";
import type { MatrixRow } from "./FeatureMatrix";
import { describeReload } from "./features";
import type { DefinitionReportLike } from "./DefinitionsSection";

const reasons: FailureReasons = {
  [Code.FailedPrecondition]: "このバックエンドの起動のしかたでは使えません",
};

const describe = (action: string, err: unknown) => failureMessage(action, err, reasons);
const listFailure = (err: unknown) => describe("使える機能の一覧の取得", err);
const definitionsFailure = (err: unknown) => describe("外の定義の取得", err);

/** 一覧の1行。参照先は、指定（タグなど）があればその名前、なければコミットの頭で出す。 */
export function matrixRow({ component, source, features }: ComponentFeatures): MatrixRow {
  const resolved = source?.build?.resolved;
  return { component, version: resolved?.spec?.ref || shortCommit(resolved?.commit ?? ""), features };
}

/** 外の定義を読み直せたときの知らせ。at は読み直した時刻。 */
export interface ReloadResult {
  at: Date;
  text: string;
}

const noReport: DefinitionReportLike = { dir: "", kinds: [], unused: [] };

/**
 * 使える機能の一覧と、外の定義。開いたときに読み、check で一覧を、reloadDefinitions で外の定義を読み直す。定義が変わると
 * 使える機能も変わるので、外の定義を読み直したあとは一覧も取り直す。
 */
export function useFeatures() {
  const { features } = useApi();
  const [checking, setChecking] = useState(false);
  const [reloading, setReloading] = useState(false);
  const fetchList = useCallback(
    (signal: AbortSignal) =>
      features
        .listFeatures({}, { signal })
        .then((res) => ({ rows: res.components.map(matrixRow) }))
        // 止めた読み込みのあとには、次の読み込みが続いている。
        .finally(() => signal.aborted || setChecking(false)),
    [features],
  );
  const fetchDefinitions = useCallback(
    (signal: AbortSignal) =>
      features.getDefinitions({}, { signal }).then((res) => ({ report: res.report ?? noReport })),
    [features],
  );
  const { value: list, reload: reloadList } = useReloadable(fetchList, listFailure);
  const { value: definitions, reload: readReport } = useReloadable(fetchDefinitions, definitionsFailure);
  const check = () => {
    setChecking(true);
    reloadList();
  };
  const [reloaded, setReloaded] = useState<ReloadResult>();
  const { error: reloadError, act } = useAction(describe, () => {
    readReport();
    check();
  });
  return {
    list,
    checking,
    check,
    definitions,
    reloading,
    reloadError,
    reloaded,
    reloadDefinitions: () => {
      const before = definitions.state === "loaded" ? definitions.report : noReport;
      setReloading(true);
      setReloaded(undefined);
      void act("外の定義の読み直し", () => features.reloadDefinitions({}))
        .then((result) => {
          if (result.ok) {
            setReloaded({ at: new Date(), text: describeReload(before, result.value.report ?? noReport) });
          }
        })
        .finally(() => setReloading(false));
    },
  };
}
