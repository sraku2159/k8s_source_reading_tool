import type { Trace } from "../../gen/ui/v1/ui_pb";

/** 関係する処理に分ける基準にした、記録の中で最初に作られたオブジェクト。 */
export interface OriginView {
  /** 名前空間/名前（名前空間に属さないものは名前だけ）。 */
  name: string;
  /** 作ったステップの ID と、処理の流れの順の番号。 */
  stepId: string;
  order: number;
  /** オブジェクトを置いた etcd のキー。種類が分かる。 */
  key?: string;
  /** 作成を要求したユーザー。 */
  requester?: string;
}

/** 分ける基準にしたオブジェクト。送信したオブジェクトを基準にしたトレースと、基準を残していないトレースでは undefined。 */
export function originOf(trace: Trace): OriginView | undefined {
  const origin = trace.result?.origin;
  const index = trace.steps.findIndex((s) => s.id === origin?.step);
  const step = trace.steps[index];
  if (!origin || !step) {
    return undefined;
  }
  return {
    name: origin.namespace ? `${origin.namespace}/${origin.name}` : origin.name,
    stepId: step.id,
    order: index + 1,
    key: step.extracted.key || undefined,
    requester: step.extracted.requester || undefined,
  };
}
