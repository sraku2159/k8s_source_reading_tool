import type { LaunchArgs, ProcessFailure } from "../../gen/ui/v1/ui_pb";
import { changedOptions } from "./changedOptions";
import { countChanges } from "./launchMode";

/** パネルに出す、プロセスの失敗の説明。heading は何が起きたか、detail はだれが終わらせたかと、次に見る所。 */
export interface FailureText {
  heading: string;
  detail: string;
}

/** シグナルで終わったときの終了コード（domain.ProcessExit.Code）。 */
const signaled = -1;

/**
 * 失敗を、コンポーネントのプロセスが自分で終わったのか、このツールが起動をやめたのかに分けて説明する。
 * 理由も終了コードもなければ、残っていないと書く。
 */
export function describeFailure({ exitCode, reason }: Pick<ProcessFailure, "exitCode" | "reason">): FailureText {
  if (exitCode !== undefined) {
    return {
      heading:
        exitCode === signaled ? "プロセスがシグナルで終わりました" : `プロセスが終了コード ${exitCode} で終わりました`,
      detail: "このツールが止めたのではなく、コンポーネントのプロセスが終わりました。原因は下のログで確かめられます。",
    };
  }
  if (reason !== "") {
    return {
      heading: "起動できませんでした",
      detail:
        "プロセスが自分で終わったのではなく、このツールがプロセスを作れなかったか、準備ができるのを待つのをやめて止めました。",
    };
  }
  return {
    heading: "プロセスが失敗しています",
    detail:
      "理由と終了コードは残っていません。このツールのバックエンドを起動し直したあとや、エージェントとの接続が切れていたあいだの失敗では、失敗したときの通知を受け取れません。",
  };
}

/**
 * 失敗の種類（docs/decisions/0036-dynamic-capabilities.md の「失敗の種類を分ける」）。
 *   - unsupported: このツールが対応していない（起動オプションと環境変数を合わせるための事実を、バイナリから読めなかった）。
 *   - adjusted: このツールが起動オプションを変えて起動したあとに、プロセスが終わった。環境変数を渡しただけなら、そのマシンで動かすのに
 *     要るものなので、ここには入れない。
 *   - refused: 設定のページで変えた起動オプションを受け取れないというエラーを書いて、プロセスが終わった。ログの行で分かるので、
 *     ほかの種類より先に決める（refusedOptions.ts）。
 *   - configured: 設定のページで変えた起動オプションを渡していて、プロセスが自分で終わった。変えたことが原因かは分からない。
 *   - component: このツールも利用者も起動オプションを変えていなくて、コンポーネントのプロセスが自分で終わった。
 *   - undetermined: 終了コードがなく（プロセスを作れなかったか、準備を待つのをやめた）、ツールとコンポーネントのどちらが
 *     原因かを決められない。
 *   - unknown: 理由も終了コードも残っていない。
 */
export type FailureKind =
  "refused" | "unsupported" | "adjusted" | "configured" | "component" | "undetermined" | "unknown";

/**
 * 失敗と、最後の起動での起動オプションの渡し方から、失敗の種類を決める。refused は、変えた起動オプションを受け取れないという
 * エラーがログにあるか。
 */
export function failureKind(
  { exitCode, reason }: Pick<ProcessFailure, "exitCode" | "reason">,
  launch?: Pick<LaunchArgs, "adjustments" | "undecided" | "settings">,
  refused = false,
): FailureKind {
  if (exitCode === undefined && reason === "") {
    return "unknown";
  }
  if (refused && exitCode !== undefined) {
    return "refused";
  }
  if ((launch?.undecided.length ?? 0) > 0) {
    return "unsupported";
  }
  if (countChanges(launch?.adjustments ?? []).options > 0) {
    return "adjusted";
  }
  if (exitCode === undefined) {
    return "undetermined";
  }
  return changedOptions(launch?.settings).length > 0 ? "configured" : "component";
}

/** コンポーネント name の失敗の種類の説明。label は種類の名前、note はそう分けた理由と、次に確かめること。 */
export function describeKind(name: string, kind: FailureKind): { label: string; note: string } {
  switch (kind) {
    case "refused":
      return {
        label: `${name} が設定のページで変えた起動オプションを受け取れずに終わりました`,
        note: "どの起動オプションかと、そう書いてあるログの行は、下の「設定のページで変えた起動オプション」に出ます。",
      };
    case "configured":
      return {
        label: "設定のページで変えた起動オプションを渡したあとの失敗です",
        note: "変えたことが原因の可能性があります。変えた起動オプションは下の「設定のページで変えた起動オプション」に出ます。",
      };
    case "unsupported":
      return {
        label: "このツールが対応していない可能性があります",
        note: "ビルドしたバイナリを調べられず、起動オプションか環境変数を合わせられないまま起動しました。調べられなかったものと理由は、下の「起動オプションと環境変数」で確かめられます。",
      };
    case "adjusted":
      return {
        label: "このツールが起動オプションを変えたあとの失敗です",
        note: "変えたことが原因の可能性があります。何を変えたかは、下の「起動オプションと環境変数」で確かめられます。",
      };
    case "component":
      return {
        label: `${name} 自体の失敗です`,
        note: "このツールは起動オプションを変えていません。渡した環境変数があれば、下の「起動オプションと環境変数」に出ます。",
      };
    case "undetermined":
      return {
        label: "失敗の種類を1つに決められません",
        note: `このバージョンで準備ができたかを確かめる方法に、このツールが対応していないか、${name} が準備を終えられなかった可能性があります。どちらかは、下のログで確かめられます。`,
      };
    case "unknown":
      return { label: "失敗の種類は分かりません", note: "判断に使う終了コードと理由が残っていません。" };
  }
}
