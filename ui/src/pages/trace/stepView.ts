import type { Access, CorrelationKey, Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";

/** 根拠の値の1つの表示。label は値の種類の名前。 */
export interface BasisPart {
  label: string;
  value: string;
}

/** 関連付けのキーの種類ごとの名前（domain.CorrelationKeyKind と correlationrule/builtin のキー）。 */
const keyLabels: Readonly<Record<string, string>> = {
  resourceVersion: "resourceVersion",
  "workqueue-key": "workqueue のキー",
  goroutine: "goroutine",
  "audit-id": "Audit-ID",
  uid: "UID",
  "pod-name": "Pod の名前",
};

/** etcd のキーと revision の組のキーの種類。値は `<キー>@<revision>`（correlationrule/builtin の KeyEtcdKeyRevision）。 */
const etcdKeyRevision = "etcd-key-revision";

/**
 * 関連付けのキーを、種類の名前と値の組に直す。etcd のキーと revision の組は、最後の @ で2つに分ける。
 * 知らない種類は、種類の文字列をそのまま名前にする。
 */
export function describeBasis(key: CorrelationKey): BasisPart[] {
  if (key.kind === etcdKeyRevision) {
    const at = key.value.lastIndexOf("@");
    if (at >= 0) {
      return [
        { label: "etcd のキー", value: key.value.slice(0, at) },
        { label: "revision", value: key.value.slice(at + 1) },
      ];
    }
    return [{ label: "etcd のキーと revision", value: key.value }];
  }
  return [{ label: keyLabels[key.kind] ?? key.kind, value: key.value }];
}

/**
 * 関連付けの相手。トレースのステップなら step を、Service へのアクセスなら access を持つ。どちらでもなければ（トレースに
 * ない相手）、id だけを持つ。
 */
export interface StepRef {
  id: string;
  step?: Step;
  access?: Access;
}

/** このステップとほかのステップの関連付け。direction は、相手がこのステップの前（from）か次（to）か。 */
export interface StepLinkView {
  direction: "from" | "to";
  other: StepRef;
  rule: string;
  basis: CorrelationKey[];
}

/** ステップのページに出すもの。 */
export interface StepView {
  step: Step;
  /** トレースのステップの並び（処理の流れの順）の中の位置（1から）。 */
  position: number;
  /** 記録の途中か（関連付けは、完了したときに決まる）。 */
  recording: boolean;
  /** 関連付けられなかった処理か。 */
  uncorrelated: boolean;
  /** 前のステップとの関連付け、次のステップとの関連付けの順。それぞれ相手の並びの順に並べる。 */
  links: StepLinkView[];
}

/**
 * トレースのうち、ステップ stepId に関わるものを、ステップのページに出す形にする。トレースにないステップなら
 * undefined。関連付けの相手が Service へのアクセス（ステップではないので並びに位置がない）なら、アクセスを
 * 持たせてステップの相手の後に並べる。相手がトレースにないときは、相手の ID だけを持たせる。
 */
export function buildStepView(trace: Trace, stepId: string): StepView | undefined {
  const index = trace.steps.findIndex((s) => s.id === stepId);
  const step = trace.steps[index];
  if (step === undefined) {
    return undefined;
  }
  const positions = new Map(trace.steps.map((s, i) => [s.id, i]));
  const steps = new Map(trace.steps.map((s) => [s.id, s]));
  const accesses = new Map(trace.accesses.map((a) => [a.id, a]));
  const ref = (id: string): StepRef => {
    const access = accesses.get(id);
    const step = steps.get(id);
    return { id, ...(access ? { access } : step ? { step } : {}) };
  };
  const positionOf = (l: StepLinkView) => positions.get(l.other.id) ?? trace.steps.length;
  const byPosition = (a: StepLinkView, b: StepLinkView) => positionOf(a) - positionOf(b);
  const links = trace.result?.links ?? [];
  const incoming = links
    .filter((l) => l.to === stepId)
    .map((l): StepLinkView => ({ direction: "from", other: ref(l.from), rule: l.rule, basis: l.basis }));
  const outgoing = links
    .filter((l) => l.from === stepId)
    .map((l): StepLinkView => ({ direction: "to", other: ref(l.to), rule: l.rule, basis: l.basis }));
  return {
    step,
    position: index + 1,
    recording: trace.result === undefined,
    uncorrelated: (trace.result?.uncorrelated ?? []).includes(stepId),
    links: [...incoming.sort(byPosition), ...outgoing.sort(byPosition)],
  };
}
