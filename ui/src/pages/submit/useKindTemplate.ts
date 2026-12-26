import { create } from "@bufbuild/protobuf";
import { useEffect, useRef, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { FieldSchemaSchema, type ObjectKind } from "../../gen/ui/v1/ui_pb";
import { toJsonSchema, type JsonSchema } from "./schema";
import { describeFailure } from "./submit";
import type { FailureNotice } from "../../api/failure";

/** 選んだ種類のテンプレートとスキーマを読んだ結果。 */
export type KindTemplate =
  | { state: "none" }
  | { state: "loading" }
  | { state: "error"; failure: FailureNotice }
  | { state: "loaded"; schema: JsonSchema };

/**
 * 種類のテンプレートとスキーマを GetKind で読む。load で読み始め、テンプレートが届いたら onTemplate に渡す。
 * keepManifest なら、スキーマだけを使い、テンプレートは渡さない（ゴールの YAML を読み込んだあと、フォームを出すため）。
 * 読んでいるあいだに別の種類を選んだら、前の要求はやめる。
 */
export function useKindTemplate(onTemplate: (template: string) => void) {
  const { objects } = useApi();
  const [template, setTemplate] = useState<KindTemplate>({ state: "none" });
  const pending = useRef<AbortController>(null);
  useEffect(() => () => pending.current?.abort(), []);

  const load = (kind: ObjectKind, { keepManifest = false }: { keepManifest?: boolean } = {}) => {
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    setTemplate({ state: "loading" });
    objects.getKind({ kind }, { signal: controller.signal }).then(
      (res) => {
        if (!keepManifest) {
          onTemplate(res.template);
        }
        setTemplate({ state: "loaded", schema: toJsonSchema(res.schema ?? create(FieldSchemaSchema)) });
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setTemplate({ state: "error", failure: describeFailure("テンプレートの取得", err) });
        }
      },
    );
  };
  return { template, load };
}
