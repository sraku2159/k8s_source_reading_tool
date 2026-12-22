import type { ProcessFailure } from "../../gen/ui/v1/ui_pb";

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
      detail:
        "このツールが止めたのではなく、コンポーネントのプロセスが終わりました。原因は最後のログで確かめられます。",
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
      "理由と終了コードは残っていません。このツールのバックエンドを起動し直したあとや、エージェントとの接続が切れていたあいだの失敗では、失敗したときの知らせを受け取れません。",
  };
}
