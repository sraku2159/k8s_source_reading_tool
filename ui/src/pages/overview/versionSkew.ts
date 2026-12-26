import type { ComponentVersion, VersionSkew } from "../../gen/ui/v1/ui_pb";
import type { FailureNotice } from "../../api/failure";

/** 公式の version skew policy のページ。 */
export const skewPolicyUrl = "https://kubernetes.io/releases/version-skew-policy/";

/** 組み合わせを比べた結果のうち、画面に出すもの（VersionSkew.state の値で分ける）。範囲に入っているものは出さない。 */
export interface SkewNotice {
  /** 公式の範囲から外れる組み合わせ。 */
  outside: readonly VersionSkew[];
  /** バージョンが分からず、比べられない組み合わせ。 */
  unknown: readonly VersionSkew[];
}

/** 結果を、範囲から外れるものと、比べられないものに分ける。どちらもなければ undefined。 */
export function skewNotice(results: readonly VersionSkew[]): SkewNotice | undefined {
  const outside = results.filter((r) => r.state === "too-new" || r.state === "too-old");
  const unknown = results.filter((r) => r.state === "unknown");
  return outside.length + unknown.length === 0 ? undefined : { outside, unknown };
}

/** コンポーネント name が、範囲を決める側か比べる相手として出てくる結果。 */
export function skewsOf(results: readonly VersionSkew[], name: string): readonly VersionSkew[] {
  return results.filter((r) => r.component === name || r.reference === name);
}

/** 公式の範囲から外れるコンポーネントと、その理由の文。 */
export function outsideReasons(results: readonly VersionSkew[]): Readonly<Record<string, string>> {
  const reasons: Record<string, string> = {};
  for (const r of skewNotice(results)?.outside ?? []) {
    reasons[r.component] = (reasons[r.component] ?? "") + describeSkew(r);
  }
  return reasons;
}

/** 範囲から外れる組み合わせを、バージョンと公式の範囲を添えて説明する。 */
export function describeSkew(r: VersionSkew): string {
  const newer = r.state === "too-new";
  const allowed = newer ? r.maxNewer : r.maxOlder;
  const gap = minorGap(r.componentVersion, r.referenceVersion);
  const pair = `${r.component} ${r.componentVersion?.version ?? ""} は、${r.reference} ${r.referenceVersion?.version ?? ""} より`;
  const order = newer ? "新しく" : "古く";
  const distance =
    gap === undefined ? `${newer ? "新しい" : "古い"}です。` : `${order}、マイナーバージョンが ${gap} 離れています。`;
  const range =
    allowed === 0 ? `${r.reference} より${order}できません。` : `${allowed} バージョン${newer ? "先" : "前"}までです。`;
  return `${pair}${distance}公式の範囲${allowed === 0 ? "では、" : "は、"}${range}`;
}

/** 比べられない組み合わせを、分からない理由を添えて説明する。元のエラーは分けて返す。 */
export function describeUnknownSkew(r: VersionSkew): FailureNotice {
  const reasons = [
    [r.component, r.componentVersion],
    [r.reference, r.referenceVersion],
  ] as const;
  const unknown = reasons.flatMap(([name, v]) => (v?.unknownReason ? [`${name} は、${v.unknownReason}`] : []));
  const details = reasons.flatMap(([name, v]) => (v?.unknownDetail ? [`${name}: ${v.unknownDetail}`] : []));
  return { text: `${r.component} と ${r.reference}: ${unknown.join("。")}。`, detail: details.join("\n") };
}

/** マイナーバージョンの差。メジャーバージョンが違えば undefined。 */
function minorGap(a: ComponentVersion | undefined, b: ComponentVersion | undefined): number | undefined {
  const [majorA, minorA] = (a?.version ?? "").split(".").map(Number);
  const [majorB, minorB] = (b?.version ?? "").split(".").map(Number);
  return minorA === undefined || minorB === undefined || majorA !== majorB ? undefined : Math.abs(minorA - minorB);
}
