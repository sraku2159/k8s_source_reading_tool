import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import { formatDateTime } from "../../api/timestamp";
import { GitHubTokenSource, type CheckGitHubTokenResponse, type GitHubTokenSetting } from "../../gen/ui/v1/settings_pb";

/** トークンを渡す環境変数の名前（cmd/kaidoku-dev の GitHubTokenEnv）。 */
export const gitHubTokenEnv = "KAIDOKU_GITHUB_TOKEN";

/** いま使っているトークン。値はバックエンドも返さないので、あるかどうかと、どこから渡したかだけを言う。 */
export function describeToken(setting: GitHubTokenSetting): string {
  switch (setting.source) {
    case GitHubTokenSource.MISSING:
      return "未設定";
    case GitHubTokenSource.SAVED:
      return `設定済み（この画面で ${formatDateTime(setting.savedAt)} に保存）`;
    case GitHubTokenSource.ENV:
      return `設定済み（環境変数 ${gitHubTokenEnv} の値）`;
    case GitHubTokenSource.UNSPECIFIED:
      return "不明";
  }
}

/** トークンを試した結果。ok は、GitHub がトークンを受け付けたこと。 */
export interface TokenCheck {
  ok: boolean;
  text: string;
  /** 元のエラーの文（英語）。なければ空。 */
  detail: string;
}

export function describeCheck(res: CheckGitHubTokenResponse): TokenCheck {
  if (res.rejected) {
    return {
      ok: false,
      detail: "",
      text: "GitHub がこのトークンを受け付けませんでした。期限が切れたか、取り消されたか、入力が違います。GitHub で新しいトークンを作り、入れ替えてください。",
    };
  }
  if (res.problem !== "") {
    return {
      ok: false,
      detail: res.problem,
      text: "GitHub に問い合わせられず、このトークンが使えるかは分かりませんでした。インターネットにつながっているかを確かめて、もう一度試してください。",
    };
  }
  const scopes =
    res.scopes.length > 0
      ? `このトークンには ${res.scopes.join("、")} の権限が付いています。このツールは公開の情報を読むだけなので、権限のないトークンに替えると安全です。`
      : "";
  return { ok: true, detail: "", text: `GitHub に ${res.login} のトークンとして受け付けられました。${scopes}` };
}

/** 保存、削除、確認を、バックエンドが断ったか、バックエンドに届かなかったときの通知。 */
export function describeTokenError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, {
    [Code.InvalidArgument]:
      "トークンの形ではありません。空白や改行が入っていないかを確かめてください。保存していません",
    [Code.FailedPrecondition]: `環境変数 ${gitHubTokenEnv} のトークンを使っているか、トークンがありません。この画面を読み直してください`,
  });
}
